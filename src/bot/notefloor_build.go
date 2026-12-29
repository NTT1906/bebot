package bot

import (
	"context"
	"fmt"
	"log"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"bebot/src/config"
	"bebot/src/notefloor"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

func (b *Bot) blockNameAt(pos protocol.BlockPos) (string, bool) {
	b.mu.Lock()
	cc := b.chunkCache
	reg := b.blockRegistry
	rid, ok := b.blockRuntimeIDs[pos]
	isAir := b.isAirRuntimeIDLocked(rid)
	b.mu.Unlock()
	if !ok && cc != nil && cc.IsEnabled() {
		rid, ok = cc.BlockAt(pos)
		if ok {
			b.mu.Lock()
			isAir = b.isAirRuntimeIDLocked(rid)
			b.mu.Unlock()
		}
	}
	if !ok {
		return "", false
	}
	if isAir {
		return "air", true
	}
	if reg == nil || !reg.IsLoaded() {
		return "", false
	}
	name, ok := reg.ResolveName(rid)
	if !ok {
		return "", false
	}
	return strings.TrimPrefix(strings.ToLower(name), "minecraft:"), true
}

func (b *Bot) breakBlockWait(ctx context.Context, pos protocol.BlockPos) bool {
	if name, ok := b.blockNameAt(pos); ok && isAirBlockName(name) {
		return true
	}
	b.mu.Lock()
	b.breakUntilAir = true
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.breakUntilAir = false
		stillBreaking := b.breakTarget != nil
		b.mu.Unlock()
		if stillBreaking {
			b.stopBreaking()
		}
	}()
	b.startBreaking(pos, true, false)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			b.stopBreaking()
			return false
		}
		if name, ok := b.blockNameAt(pos); ok && isAirBlockName(name) {
			b.stopBreaking()
			// Wait a few server ticks so any in-flight PredictDestroyBlock /
			// UseItemActionBreakBlock / AbortBreak packet finishes on BDS before
			// placing the replacement block (especially with Haste 255).
			select {
			case <-ctx.Done():
				return false
			case <-time.After(150 * time.Millisecond):
			}
			return true
		}
		select {
		case <-ctx.Done():
			b.stopBreaking()
			return false
		case <-time.After(50 * time.Millisecond):
		}
	}
	b.stopBreaking()
	name, ok := b.blockNameAt(pos)
	return ok && isAirBlockName(name)
}

func (b *Bot) countNoteBlocksInInv() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	total := 0
	for i := 0; i < 36 && i < len(b.inventory); i++ {
		it := b.inventory[i]
		if it.Stack.Count == 0 {
			continue
		}
		clean := strings.TrimPrefix(strings.ToLower(b.itemNameLocked(it.Stack.ItemType.NetworkID)), "minecraft:")
		if clean == "noteblock" || clean == "note_block" {
			total += int(it.Stack.Count)
		}
	}
	return total
}

func (b *Bot) selectBlockForBuild(matchFn func(cleanName string) bool) (string, bool) {
	return b.selectInventoryItem(func(clean string, item protocol.ItemInstance) bool {
		return isPlaceableBlockItem(clean, item) && matchFn(clean)
	}, 20*time.Millisecond)
}

func (b *Bot) placeBlockWithMatch(ctx context.Context, pos protocol.BlockPos, matchFn func(cleanName string) bool, missingDesc string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if _, ok := b.selectBlockForBuild(matchFn); !ok {
		return fmt.Errorf("missing %s in inventory", missingDesc)
	}
	if !b.placeBlockInternal(pos, true) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
		if cur, known := b.blockNameAt(pos); known && matchFn(cur) {
			return nil
		}
		if _, ok := b.selectBlockForBuild(matchFn); !ok {
			return fmt.Errorf("missing %s in inventory", missingDesc)
		}
		if !b.placeBlockInternal(pos, true) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
			if cur, known := b.blockNameAt(pos); known && matchFn(cur) {
				return nil
			}
			return fmt.Errorf("place failed at (%d,%d,%d)", pos.X(), pos.Y(), pos.Z())
		}
	}
	return nil
}

func isSolidSupportBlock(clean string) bool {
	b := strings.TrimPrefix(strings.ToLower(clean), "minecraft:")
	if isAirBlockName(clean) || notefloor.IsGravityBlock(clean) {
		return false
	}
	switch b {
	case "water", "flowing_water", "lava", "flowing_lava",
		"short_grass", "tall_grass", "grass", "fern", "large_fern",
		"deadbush", "snow_layer", "vine", "torch", "soul_torch",
		"redstone_torch", "redstone_wire", "carpet", "flower",
		"yellow_flower", "red_flower", "noteblock", "note_block":
		return false
	}
	return true
}

func (b *Bot) buildNoteBlockUnder(ctx context.Context, pos protocol.BlockPos, inst int) error {
	above := protocol.BlockPos{pos.X(), pos.Y() + 1, pos.Z()}
	if name, ok := b.blockNameAt(above); ok && !isAirBlockName(name) {
		if !b.breakBlockWait(ctx, above) {
			return fmt.Errorf("failed clearing block above (%d,%d,%d)", above.X(), above.Y(), above.Z())
		}
	}

	under := protocol.BlockPos{pos.X(), pos.Y() - 1, pos.Z()}
	underName, underKnown := b.blockNameAt(under)
	needUnderReplace := !underKnown || isAirBlockName(underName) ||
		notefloor.InstrumentFromUnderBlock(underName) != inst

	if !needUnderReplace {
		return nil
	}
	if curName, ok := b.blockNameAt(pos); ok && !isAirBlockName(curName) && curName != "noteblock" && curName != "note_block" {
		if !b.breakBlockWait(ctx, pos) {
			return fmt.Errorf("failed breaking (%d,%d,%d)", pos.X(), pos.Y(), pos.Z())
		}
	}
	if underKnown && !isAirBlockName(underName) {
		if !b.breakBlockWait(ctx, under) {
			return fmt.Errorf("failed breaking under-block (%d,%d,%d)", under.X(), under.Y(), under.Z())
		}
	}
	if inst == 3 {
		support := protocol.BlockPos{pos.X(), pos.Y() - 2, pos.Z()}
		supName, supKnown := b.blockNameAt(support)
		if !supKnown || !isSolidSupportBlock(supName) {
			log.Printf("bebot: [NoteFloor] snare support needed at (%d,%d,%d) (found=%q known=%v)\n",
				support.X(), support.Y(), support.Z(), supName, supKnown)
			if supKnown && supName != "" && !strings.HasSuffix(strings.ToLower(supName), "air") {
				if !b.breakBlockWait(ctx, support) {
					return fmt.Errorf("failed breaking non-solid support %s (%d,%d,%d)", supName, support.X(), support.Y(), support.Z())
				}
			}
			supportMatch := func(clean string) bool {
				return isSolidSupportBlock(clean)
			}
			if err := b.placeBlockWithMatch(ctx, support, supportMatch, "solid support block"); err != nil {
				return fmt.Errorf("%s (%v)", notefloor.InstrumentName(inst), err)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(150 * time.Millisecond):
			}
		}
	}
	underMatch := func(clean string) bool {
		if clean == "noteblock" || clean == "note_block" {
			return false
		}
		return notefloor.InstrumentFromUnderBlock(clean) == inst
	}
	return b.placeBlockWithMatch(ctx, under, underMatch, fmt.Sprintf("%s (%s) block", notefloor.InstrumentName(inst), notefloor.InstrumentUnderBlock(inst)))
}

func (b *Bot) buildNoteBlockTop(ctx context.Context, pos protocol.BlockPos) error {
	curName, curKnown := b.blockNameAt(pos)
	if curKnown && (curName == "noteblock" || curName == "note_block") {
		return nil
	}
	if curKnown && !isAirBlockName(curName) {
		if !b.breakBlockWait(ctx, pos) {
			return fmt.Errorf("failed breaking (%d,%d,%d)", pos.X(), pos.Y(), pos.Z())
		}
	}
	nbMatch := func(clean string) bool {
		return clean == "noteblock" || clean == "note_block"
	}
	return b.placeBlockWithMatch(ctx, pos, nbMatch, "noteblock")
}

func (b *Bot) buildNoteBlockSpot(ctx context.Context, pos protocol.BlockPos, inst int) error {
	if err := b.buildNoteBlockUnder(ctx, pos, inst); err != nil {
		return err
	}
	return b.buildNoteBlockTop(ctx, pos)
}

func (b *Bot) refreshNoteFloorChunks(ctx context.Context, eyePos mgl32.Vec3) {
	b.mu.Lock()
	cc := b.chunkCache
	c := b.conn
	if cc == nil || !cc.IsEnabled() || c == nil {
		b.mu.Unlock()
		return
	}
	cx := int32(math.Floor(float64(eyePos.X())))
	cy := int32(math.Floor(float64(eyePos.Y())))
	cz := int32(math.Floor(float64(eyePos.Z())))
	subPos := protocol.SubChunkPos{cx >> 4, cy >> 4, cz >> 4}
	b.mu.Unlock()

	// Always request all 27 sub-chunks explicitly (MissingOffsets() returns empty when
	// sub-chunks are already cached, so it wouldn't refresh stale data).
	offsets := make([]protocol.SubChunkOffset, 0, 27)
	for dx := int8(-1); dx <= 1; dx++ {
		for dy := int8(-1); dy <= 1; dy++ {
			for dz := int8(-1); dz <= 1; dz++ {
				offsets = append(offsets, protocol.SubChunkOffset{dx, dy, dz})
			}
		}
	}
	b.requestSubChunks(subPos, offsets)
	select {
	case <-ctx.Done():
	case <-time.After(300 * time.Millisecond):
	}
}

func (b *Bot) startNoteFloorClean() {
	b.runNoteFloorTask(false, func(ctx context.Context, _ <-chan time.Duration) {
		existing, err := b.scanNoteFloorBlocks(8)
		if err != nil {
			b.reply("[NoteFloor] Clean failed: " + err.Error())
			return
		}
		b.mu.Lock()
		eyePos := b.pos
		isCreative := b.gameMode == 1 || b.gameMode == 4
		maxReach := float32(5.5)
		if isCreative {
			maxReach = 7.0
		}
		b.mu.Unlock()

		var targets []protocol.BlockPos
		for _, pos := range existing {
			if isPosWithinReach(eyePos, pos, maxReach) {
				targets = append(targets, pos)
			}
		}
		if len(targets) == 0 {
			b.reply("[NoteFloor] Clean: no note blocks within build reach.")
			return
		}
		// Break top-down so upper layers clear before lower ones.
		sort.Slice(targets, func(i, j int) bool {
			if targets[i].Y() != targets[j].Y() {
				return targets[i].Y() > targets[j].Y()
			}
			return targets[i].X() < targets[j].X()
		})

		b.reply(fmt.Sprintf("[NoteFloor] Cleaning %d note block(s) and their under-blocks...", len(targets)))
		broken := 0
		if isCreative {
			// Queue creative breaks into PlayerAuthInput.BlockActions (up to 32/tick)
			// so BDS processes StartBreak + PredictDestroyBlock via the official tick flow.
			var allBreak []protocol.BlockPos
			for _, pos := range targets {
				if name, ok := b.blockNameAt(pos); ok && !isAirBlockName(name) {
					allBreak = append(allBreak, pos)
				}
				under := protocol.BlockPos{pos.X(), pos.Y() - 1, pos.Z()}
				if uName, ok := b.blockNameAt(under); ok && !isAirBlockName(uName) {
					allBreak = append(allBreak, under)
				}
			}
			for pass := 0; pass < 4 && len(allBreak) > 0; pass++ {
				prevCount := len(allBreak)
				b.mu.Lock()
				b.creativeBreakQueue = append(b.creativeBreakQueue[:0], allBreak...)
				b.mu.Unlock()
				for {
					if ctx.Err() != nil {
						b.mu.Lock()
						b.creativeBreakQueue = nil
						b.mu.Unlock()
						b.reply(fmt.Sprintf("[NoteFloor] Clean stopped (pass %d).", pass+1))
						return
					}
					b.mu.Lock()
					left := len(b.creativeBreakQueue)
					b.mu.Unlock()
					if left == 0 {
						break
					}
					select {
					case <-ctx.Done():
						b.mu.Lock()
						b.creativeBreakQueue = nil
						b.mu.Unlock()
						return
					case <-time.After(50 * time.Millisecond):
					}
				}
				// Re-sync sub-chunks from the server so our memory matches the real world
				// instead of looping on stale UpdateBlock cache entries.
				select {
				case <-ctx.Done():
					return
				case <-time.After(250 * time.Millisecond):
				}
				b.refreshNoteFloorChunks(ctx, eyePos)
				var remaining []protocol.BlockPos
				for _, bp := range allBreak {
					if name, ok := b.blockNameAt(bp); ok && !isAirBlockName(name) {
						remaining = append(remaining, bp)
					}
				}
				log.Printf("bebot: [NoteFloor] clean pass %d: %d/%d block(s) remaining\n", pass+1, len(remaining), prevCount)
				allBreak = remaining
				if len(remaining) >= prevCount {
					break
				}
			}
			broken = len(targets)
			for _, pos := range targets {
				if name, ok := b.blockNameAt(pos); ok && !isAirBlockName(name) {
					broken--
				}
			}
		} else {
			for _, pos := range targets {
				if ctx.Err() != nil {
					b.reply(fmt.Sprintf("[NoteFloor] Clean stopped after %d/%d note block(s).", broken, len(targets)))
					return
				}
				if name, ok := b.blockNameAt(pos); ok && !isAirBlockName(name) {
					b.breakBlockWait(ctx, pos)
				}
				under := protocol.BlockPos{pos.X(), pos.Y() - 1, pos.Z()}
				if uName, ok := b.blockNameAt(under); ok && !isAirBlockName(uName) {
					if isPosWithinReach(eyePos, under, maxReach) {
						b.breakBlockWait(ctx, under)
					}
				}
				broken++
			}
		}
		b.mu.Lock()
		b.noteFloorBlocks = nil
		b.noteFloorMap = make(map[int]protocol.BlockPos)
		b.noteFloorMultiMap = make(map[uint32]protocol.BlockPos)
		b.noteBlockPitches = make(map[protocol.BlockPos]int)
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[NoteFloor] Cleaned %d/%d note block(s).", broken, len(targets)))
	})
}

func (b *Bot) startNoteFloorBuild(args []string) {
	if len(args) >= 1 && (strings.EqualFold(args[0], "clean") || strings.EqualFold(args[0], "clear")) {
		b.startNoteFloorClean()
		return
	}
	type buildReq struct {
		inst  int
		count int
	}
	var reqs []buildReq
	var label string
	isTest := false
	testInst := 0

	if len(args) >= 1 && strings.EqualFold(args[0], "test") {
		isTest = true
		if len(args) >= 2 {
			if inst, ok := notefloor.ParseInstrumentArg(args[1]); ok {
				testInst = inst
			}
		}
		label = fmt.Sprintf("layout test (%s)", notefloor.InstrumentName(testInst))
	} else if len(args) == 2 {
		if inst, ok := notefloor.ParseInstrumentArg(args[0]); ok {
			if cnt, err := strconv.Atoi(args[1]); err == nil && cnt > 0 {
				reqs = []buildReq{{inst: inst, count: cnt}}
				label = fmt.Sprintf("%s x%d", notefloor.InstrumentName(inst), cnt)
			}
		}
	}

	var song notefloor.Song
	isSong := !isTest && len(reqs) == 0
	if isSong {
		songPath := strings.Trim(strings.Join(args, " "), "\"'")
		var err error
		song, err = notefloor.LoadSong(songPath)
		if err != nil {
			b.reply("[NoteFloor] Failed to load song: " + err.Error())
			return
		}
		label = fmt.Sprintf("%q", song.Name)
	}

	b.runNoteFloorTask(false, func(ctx context.Context, _ <-chan time.Duration) {
		existing, err := b.scanNoteFloorBlocks(8)
		if err != nil {
			b.reply("[NoteFloor] Build failed: " + err.Error())
			return
		}

		haveByInst := make(map[int]int)
		existingMap := make(map[protocol.BlockPos]bool, len(existing))
		blockInst := make(map[protocol.BlockPos]int, len(existing))
		yCounts := make(map[int32]int)
		for _, pos := range existing {
			existingMap[pos] = true
			inst := b.noteBlockInstrumentAt(pos)
			blockInst[pos] = inst
			haveByInst[inst]++
			yCounts[pos.Y()]++
		}

		b.mu.Lock()
		eyePos := b.pos
		maxReach := float32(5.0)
		if b.gameMode == 1 || b.gameMode == 4 {
			maxReach = 7.0
		}
		b.mu.Unlock()

		bx := int32(math.Floor(float64(eyePos.X())))
		bz := int32(math.Floor(float64(eyePos.Z())))
		floorY := int32(math.Floor(float64(eyePos.Y()) - 1.62))
		bestYCount := 0
		for y, c := range yCounts {
			if c > bestYCount {
				bestYCount = c
				floorY = y
			}
		}

		needByInst := make(map[int]int)
		if isSong {
			for _, n := range song.UsedNotes {
				if n.Inst >= 0 && n.Inst <= notefloor.MaxInstrumentID() {
					needByInst[n.Inst]++
				}
			}
			var instList []int
			for inst, need := range needByInst {
				if have := haveByInst[inst]; have < need {
					instList = append(instList, inst)
				}
			}
			sort.Ints(instList)
			for _, inst := range instList {
				reqs = append(reqs, buildReq{inst: inst, count: needByInst[inst] - haveByInst[inst]})
			}
		}

		if !isTest && len(reqs) == 0 {
			b.reply(fmt.Sprintf("[NoteFloor] Build (%s): all required instruments already exist.", label))
			return
		}

		// Collect candidate spots on floorY first, then spill to lower layer (floorY-3)
		// if needed. A 3-block vertical gap keeps floorY's under-block (floorY-1) from
		// touching/muting a lower note block (floorY-3), leaving air at floorY-2.
		type candSpot struct {
			pos  protocol.BlockPos
			dist float32
		}
		collectLayerSpots := func(layerY int32) (air []candSpot, surplus []candSpot) {
			for dx := int32(-6); dx <= 6; dx++ {
				for dz := int32(-6); dz <= 6; dz++ {
					x := bx + dx
					z := bz + dz
					feetY := int32(math.Floor(float64(eyePos.Y()) - 1.62))
					if x == bx && z == bz && (layerY == feetY || layerY == feetY+1 || layerY-1 == feetY || layerY-1 == feetY+1) {
						continue
					}
					pos := protocol.BlockPos{x, layerY, z}
					under := protocol.BlockPos{x, layerY - 1, z}
					if !isPosWithinReach(eyePos, pos, maxReach) || !isPosWithinReach(eyePos, under, maxReach) {
						continue
					}
					center := mgl32.Vec3{float32(x) + 0.5, float32(layerY) + 0.5, float32(z) + 0.5}
					diff := center.Sub(eyePos)
					dist := float32(math.Sqrt(float64(diff.Dot(diff))))
					name, known := b.blockNameAt(pos)
					if known && isAirBlockName(name) {
						air = append(air, candSpot{pos: pos, dist: dist})
					} else if existingMap[pos] && isSong {
						inst := blockInst[pos]
						if haveByInst[inst] > needByInst[inst] {
							surplus = append(surplus, candSpot{pos: pos, dist: dist})
						}
					}
				}
			}
			sort.Slice(air, func(i, j int) bool { return air[i].dist < air[j].dist })
			sort.Slice(surplus, func(i, j int) bool { return surplus[i].dist < surplus[j].dist })
			return air, surplus
		}

		b.mu.Lock()
		layout := b.noteFloorLayout
		cfg := b.cfg
		b.mu.Unlock()
		if layout == "" {
			layout = config.NoteFloorLayout(cfg)
		}

		// Collect candidate spots according to the selected layout:
		//   v1 (default): boxed 3-block spacing (floorY, ±3, ±6 -> e.g. Y=62, 65, 68, 71).
		//   v2:           walkable 4-block gap above feet layer (feetY-1, feetY-4, feetY+3, feetY+6 -> e.g. Y=63, 60, 67, 70).
		var layerYs []int32
		var v2HeadBlockY int32
		hasV2HeadBlockY := false
		if layout == "v2" {
			feetY := int32(math.Floor(float64(eyePos.Y()) - 1.62))
			v2HeadBlockY = feetY + 3 // under-block at feetY+2, snare support would sit at feetY+1 (head height)
			hasV2HeadBlockY = true
			for _, ly := range []int32{feetY - 1, feetY - 4, feetY + 3, feetY + 6} {
				dy := float32(math.Abs(float64(float32(ly) + 0.5 - eyePos.Y())))
				if dy <= maxReach {
					layerYs = append(layerYs, ly)
				}
			}
		} else {
			layerYs = []int32{floorY}
			for _, off := range []int32{-3, 3, -6, 6} {
				ly := floorY + off
				dy := float32(math.Abs(float64(float32(ly) + 0.5 - eyePos.Y())))
				if dy <= maxReach {
					layerYs = append(layerYs, ly)
				}
			}
		}
		expandMode := config.NoteFloorExpandOn(b.cfg) && b.countNoteBlocksInInv() > 0
		layerNames := make([]string, len(layerYs))
		seenSpot := make(map[protocol.BlockPos]bool)
		var allAir, allSurplus, spots []candSpot
		for i, ly := range layerYs {
			layerNames[i] = fmt.Sprintf("Y=%d", ly)
			air, surplus := collectLayerSpots(ly)
			for _, s := range air {
				seenSpot[s.pos] = true
				allAir = append(allAir, s)
			}
			for _, s := range surplus {
				seenSpot[s.pos] = true
				allSurplus = append(allSurplus, s)
			}
			if !expandMode {
				spots = append(spots, air...)
				spots = append(spots, surplus...)
			}
		}
		if isTest {
			spots = allAir
			if len(spots) == 0 {
				b.reply(fmt.Sprintf("[NoteFloor] Build test (%s): no empty reachable spots across %s.", layout, strings.Join(layerNames, ", ")))
				return
			}
			reqs = []buildReq{{inst: testInst, count: len(spots)}}
			label = fmt.Sprintf("layout %s test (%s x%d)", layout, notefloor.InstrumentName(testInst), len(spots))
		} else if expandMode {
			// Expand mode: prefer empty air spots across all reachable layers before
			// reusing/replacing any existing surplus note blocks.
			spots = append(spots, allAir...)
			spots = append(spots, allSurplus...)
		}
		var extraSurplus []candSpot
		for _, pos := range existing {
			if seenSpot[pos] || !isSong {
				continue
			}
			inst := blockInst[pos]
			if haveByInst[inst] > needByInst[inst] {
				under := protocol.BlockPos{pos.X(), pos.Y() - 1, pos.Z()}
				if !isPosWithinReach(eyePos, pos, maxReach) || !isPosWithinReach(eyePos, under, maxReach) {
					continue
				}
				center := mgl32.Vec3{float32(pos.X()) + 0.5, float32(pos.Y()) + 0.5, float32(pos.Z()) + 0.5}
				diff := center.Sub(eyePos)
				dist := float32(math.Sqrt(float64(diff.Dot(diff))))
				extraSurplus = append(extraSurplus, candSpot{pos: pos, dist: dist})
			}
		}
		sort.Slice(extraSurplus, func(i, j int) bool { return extraSurplus[i].dist < extraSurplus[j].dist })
		spots = append(spots, extraSurplus...)
		layersDesc := strings.Join(layerNames, ", ")
		built := 0
		totalReq := 0
		for _, r := range reqs {
			totalReq += r.count
		}

		b.mu.Lock()
		prevSneaking := b.sneaking
		b.sneaking = true
		b.mu.Unlock()
		defer func() {
			b.mu.Lock()
			b.sneaking = prevSneaking
			b.mu.Unlock()
		}()
		time.Sleep(60 * time.Millisecond)

		origin := b.computeNoteFloorOrigin(existing)
		movedAny := false
		builtSpots := make([]struct {
			pos  protocol.BlockPos
			inst int
		}, 0, totalReq)
		b.reply(fmt.Sprintf("[NoteFloor] Building %d note block(s) for %s across %s...", totalReq, label, layersDesc))

		usedSpot := make([]bool, len(spots))
		mutedPosBlocked := make(map[protocol.BlockPos]bool)
		isNoteBlockPos := func(p protocol.BlockPos) bool {
			if existingMap[p] {
				return true
			}
			n, ok := b.blockNameAt(p)
			return ok && (n == "noteblock" || n == "note_block")
		}
		wouldMuteNoteBlock := func(cand protocol.BlockPos, inst int) bool {
			// Build rule: never place a note block, under-block (Y-1), or snare support (Y-2)
			// directly on top of another note block, and never place a note block directly
			// beneath an existing block that would mute it (Y+1).
			if isNoteBlockPos(protocol.BlockPos{cand.X(), cand.Y() + 1, cand.Z()}) {
				return true
			}
			if isNoteBlockPos(protocol.BlockPos{cand.X(), cand.Y() - 1, cand.Z()}) {
				return true
			}
			if isNoteBlockPos(protocol.BlockPos{cand.X(), cand.Y() - 2, cand.Z()}) {
				return true
			}
			if inst == 3 && isNoteBlockPos(protocol.BlockPos{cand.X(), cand.Y() - 3, cand.Z()}) {
				return true
			}
			return false
		}

		hasSolidSupport := func(cand protocol.BlockPos) bool {
			below2 := protocol.BlockPos{cand.X(), cand.Y() - 2, cand.Z()}
			n, ok := b.blockNameAt(below2)
			return ok && isSolidSupportBlock(n)
		}

		supportInReach := func(cand protocol.BlockPos) bool {
			support := protocol.BlockPos{cand.X(), cand.Y() - 2, cand.Z()}
			center := mgl32.Vec3{float32(support.X()) + 0.5, float32(support.Y()) + 0.5, float32(support.Z()) + 0.5}
			diff := center.Sub(eyePos)
			return float32(math.Sqrt(float64(diff.Dot(diff)))) <= maxReach
		}

		pickForInst := func(inst int, requireSolidSupport bool) (protocol.BlockPos, bool) {
			for i, cand := range spots {
				if usedSpot[i] {
					continue
				}
				if mutedPosBlocked[cand.pos] || wouldMuteNoteBlock(cand.pos, inst) {
					continue
				}
				if inst == 3 {
					// In v2 walkable layout, avoid snare on the overhead layer (feetY+3) because
					// its support block sits at head height (feetY+1).
					if hasV2HeadBlockY && cand.pos.Y() == v2HeadBlockY {
						continue
					}
					if !hasSolidSupport(cand.pos) {
						if requireSolidSupport {
							continue
						}
						// If we have to place a support block at Y-2, make sure Y-2 is within reach too!
						if !supportInReach(cand.pos) {
							continue
						}
					}
				}
				if existingMap[cand.pos] && isSong {
					curInst := blockInst[cand.pos]
					if haveByInst[curInst] <= needByInst[curInst] {
						continue
					}
					haveByInst[curInst]--
				}
				usedSpot[i] = true
				return cand.pos, true
			}
			return protocol.BlockPos{}, false
		}
		reserveSpot := func(pos protocol.BlockPos, inst int) {
			existingMap[pos] = true
			blockInst[pos] = inst
			haveByInst[inst]++
			for _, dy := range []int32{-2, -1, 1, 2} {
				mutedPosBlocked[protocol.BlockPos{pos.X(), pos.Y() + dy, pos.Z()}] = true
			}
			if inst == 3 {
				mutedPosBlocked[protocol.BlockPos{pos.X(), pos.Y() - 3, pos.Z()}] = true
			}
		}

		var missingParts []string
		for _, req := range reqs {
			for c := 0; c < req.count; c++ {
				var chosen protocol.BlockPos
				var found bool
				// For snare (sand/gravel), prefer spots that already have a solid support block
				// at Y-2 so sand never falls or requires placing a floating support block.
				if req.inst == 3 {
					chosen, found = pickForInst(req.inst, true)
					if !found {
						chosen, found = pickForInst(req.inst, false)
					}
				} else {
					chosen, found = pickForInst(req.inst, false)
				}
				if !found {
					missingParts = append(missingParts, fmt.Sprintf("%s +%d", notefloor.InstrumentName(req.inst), req.count-c))
					break
				}
				reserveSpot(chosen, req.inst)
				builtSpots = append(builtSpots, struct {
					pos  protocol.BlockPos
					inst int
				}{pos: chosen, inst: req.inst})
			}
		}
		if len(missingParts) > 0 {
			b.reply(fmt.Sprintf("[NoteFloor] Planned %d/%d block(s) across %s (still need: %s).",
				len(builtSpots), totalReq, layersDesc, strings.Join(missingParts, ", ")))
			if len(builtSpots) == 0 {
				return
			}
		}

		// Phase 1: break all obstructing/mismatched blocks first so Haste 255
		// break packets can never race with subsequent placements.
		brokeAny := false
		for _, bs := range builtSpots {
			if ctx.Err() != nil {
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				return
			}
			above := protocol.BlockPos{bs.pos.X(), bs.pos.Y() + 1, bs.pos.Z()}
			under := protocol.BlockPos{bs.pos.X(), bs.pos.Y() - 1, bs.pos.Z()}
			aboveSolid := false
			if name, ok := b.blockNameAt(above); ok && !isAirBlockName(name) {
				aboveSolid = true
			}
			underName, underKnown := b.blockNameAt(under)
			needUnderBreak := underKnown && !isAirBlockName(underName) && notefloor.InstrumentFromUnderBlock(underName) != bs.inst
			curName, curKnown := b.blockNameAt(bs.pos)
			needPosBreak := curKnown && !isAirBlockName(curName) && curName != "noteblock" && curName != "note_block"
			if !aboveSolid && !needUnderBreak && !needPosBreak {
				continue
			}
			if moved, ok := b.ensureReachableForBuild(ctx, bs.pos, origin); ok {
				movedAny = movedAny || moved
			} else if ctx.Err() != nil {
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				return
			}
			if aboveSolid {
				if !b.breakBlockWait(ctx, above) {
					b.returnToOriginIfMoved(ctx, origin, movedAny)
					b.reply(fmt.Sprintf("[NoteFloor] Build stopped: failed clearing block above (%d,%d,%d).", above.X(), above.Y(), above.Z()))
					return
				}
				brokeAny = true
			}
			if needPosBreak {
				if !b.breakBlockWait(ctx, bs.pos) {
					b.returnToOriginIfMoved(ctx, origin, movedAny)
					b.reply(fmt.Sprintf("[NoteFloor] Build stopped: failed breaking (%d,%d,%d).", bs.pos.X(), bs.pos.Y(), bs.pos.Z()))
					return
				}
				brokeAny = true
			}
			if needUnderBreak {
				if !b.breakBlockWait(ctx, under) {
					b.returnToOriginIfMoved(ctx, origin, movedAny)
					b.reply(fmt.Sprintf("[NoteFloor] Build stopped: failed breaking under-block (%d,%d,%d).", under.X(), under.Y(), under.Z()))
					return
				}
				brokeAny = true
			}
		}

		// Settle once after all breaks finish so no trailing break packet hits a newly placed block.
		if brokeAny {
			select {
			case <-ctx.Done():
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				return
			case <-time.After(250 * time.Millisecond):
			}
		}

		// Order Phase 2a neighbor-first (BFS) within each instrument group:
		// spots whose under-block touches an already-solid block go first, expanding
		// outward from existing blocks (breaking ties by closest distance to center).
		if len(builtSpots) > 1 {
			solidUnder := make(map[protocol.BlockPos]bool, len(builtSpots)*2)
			hasSolidNeighbor := func(u protocol.BlockPos) bool {
				for _, d := range [][3]int32{{-1, 0, 0}, {1, 0, 0}, {0, 0, -1}, {0, 0, 1}, {0, -1, 0}, {0, 1, 0}} {
					np := protocol.BlockPos{u.X() + d[0], u.Y() + d[1], u.Z() + d[2]}
					if solidUnder[np] {
						return true
					}
					if name, ok := b.blockNameAt(np); ok && name != "" && !strings.HasSuffix(strings.ToLower(name), "air") {
						solidUnder[np] = true
						return true
					}
				}
				return false
			}
			dist2 := func(p protocol.BlockPos) float32 {
				c := mgl32.Vec3{float32(p.X()) + 0.5, float32(p.Y()) + 0.5, float32(p.Z()) + 0.5}
				diff := c.Sub(eyePos)
				return diff.Dot(diff)
			}
			ordered := make([]struct {
				pos  protocol.BlockPos
				inst int
			}, 0, len(builtSpots))
			used := make([]bool, len(builtSpots))
			// Group by instrument so we still minimize hotbar swaps.
			instOrder := make([]int, 0)
			seenInst := make(map[int]bool)
			for _, bs := range builtSpots {
				if !seenInst[bs.inst] {
					seenInst[bs.inst] = true
					instOrder = append(instOrder, bs.inst)
				}
			}
			for _, inst := range instOrder {
				for {
					best := -1
					bestHasNeighbor := false
					bestDist := float32(math.MaxFloat32)
					for i, bs := range builtSpots {
						if used[i] || bs.inst != inst {
							continue
						}
						u := protocol.BlockPos{bs.pos.X(), bs.pos.Y() - 1, bs.pos.Z()}
						hn := hasSolidNeighbor(u)
						d := dist2(bs.pos)
						if best == -1 || (hn && !bestHasNeighbor) || (hn == bestHasNeighbor && d < bestDist) {
							best = i
							bestHasNeighbor = hn
							bestDist = d
						}
					}
					if best == -1 {
						break
					}
					used[best] = true
					ordered = append(ordered, builtSpots[best])
					u := protocol.BlockPos{builtSpots[best].pos.X(), builtSpots[best].pos.Y() - 1, builtSpots[best].pos.Z()}
					solidUnder[u] = true
				}
			}
			builtSpots = ordered
		}

		// Phase 2a: place ALL under-blocks first (grouped by instrument) so we only
		// swap each under-block into the hotbar once instead of swapping back and forth
		// with noteblocks on every single spot.
		var underReady []struct {
			pos  protocol.BlockPos
			inst int
		}
		for idx := range builtSpots {
			bs := builtSpots[idx]
			if ctx.Err() != nil {
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				return
			}
			placedOK := false
			var lastErr error
			var prevErr error
			curPos := bs.pos
			for attempt := 0; attempt < 4; attempt++ {
				if ctx.Err() != nil {
					b.returnToOriginIfMoved(ctx, origin, movedAny)
					return
				}
				if moved, ok := b.ensureReachableForBuild(ctx, curPos, origin); ok {
					movedAny = movedAny || moved
				} else if ctx.Err() != nil {
					b.returnToOriginIfMoved(ctx, origin, movedAny)
					return
				} else {
					movedAny = movedAny || moved
					lastErr = fmt.Errorf("could not reach (%d,%d,%d)", curPos.X(), curPos.Y(), curPos.Z())
				}
				if lastErr == nil {
					if err := b.buildNoteBlockUnder(ctx, curPos, bs.inst); err != nil {
						if strings.Contains(err.Error(), "missing ") {
							b.returnToOriginIfMoved(ctx, origin, movedAny)
							b.reply(fmt.Sprintf("[NoteFloor] Build stopped after %d/%d block(s): %v", built, totalReq, err))
							return
						}
						lastErr = err
					} else {
						builtSpots[idx].pos = curPos
						underReady = append(underReady, builtSpots[idx])
						placedOK = true
						break
					}
				}
				prevErr = lastErr
				log.Printf("bebot: [NoteFloor] under-block (%d,%d,%d) failed (%v); trying fallback spot\n",
					curPos.X(), curPos.Y(), curPos.Z(), prevErr)
				var alt protocol.BlockPos
				var ok bool
				if bs.inst == 3 {
					alt, ok = pickForInst(bs.inst, true)
					if !ok {
						alt, ok = pickForInst(bs.inst, false)
					}
				} else {
					alt, ok = pickForInst(bs.inst, false)
				}
				if !ok {
					break
				}
				reserveSpot(alt, bs.inst)
				curPos = alt
				lastErr = nil
			}
			if !placedOK {
				log.Printf("bebot: [NoteFloor] skipping %s after failed under-block attempts (%v)\n",
					notefloor.InstrumentName(bs.inst), prevErr)
				continue
			}
		}

		// Phase 2a retry (mirroring cageCmd): retry any under-block that still isn't
		// solid before Phase 2b places noteblocks on top.
		var retryUnder []struct {
			pos  protocol.BlockPos
			inst int
		}
		for _, bs := range underReady {
			under := protocol.BlockPos{bs.pos.X(), bs.pos.Y() - 1, bs.pos.Z()}
			uName, uKnown := b.blockNameAt(under)
			if !uKnown || isAirBlockName(uName) || notefloor.InstrumentFromUnderBlock(uName) != bs.inst {
				retryUnder = append(retryUnder, bs)
			}
		}
		for _, bs := range retryUnder {
			if ctx.Err() != nil {
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				return
			}
			_ = b.buildNoteBlockUnder(ctx, bs.pos, bs.inst)
		}

		// Phase 2b: place ALL noteblocks in one sweep (holding noteblock once!).
		var placedSpots []struct {
			pos  protocol.BlockPos
			inst int
		}
		for _, bs := range underReady {
			if ctx.Err() != nil {
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				return
			}
			under := protocol.BlockPos{bs.pos.X(), bs.pos.Y() - 1, bs.pos.Z()}
			if uName, uKnown := b.blockNameAt(under); !uKnown || isAirBlockName(uName) {
				// Never place a floating noteblock without its under-block.
				continue
			}
			if moved, ok := b.ensureReachableForBuild(ctx, bs.pos, origin); ok {
				movedAny = movedAny || moved
			} else if ctx.Err() != nil {
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				return
			} else {
				log.Printf("bebot: [NoteFloor] skipping noteblock (%d,%d,%d): out of reach\n", bs.pos.X(), bs.pos.Y(), bs.pos.Z())
				continue
			}
			if err := b.buildNoteBlockTop(ctx, bs.pos); err != nil {
				if strings.Contains(err.Error(), "missing ") {
					b.returnToOriginIfMoved(ctx, origin, movedAny)
					b.reply(fmt.Sprintf("[NoteFloor] Build stopped after %d/%d block(s): %v", built, totalReq, err))
					return
				}
				log.Printf("bebot: [NoteFloor] skipping noteblock (%d,%d,%d): %v\n", bs.pos.X(), bs.pos.Y(), bs.pos.Z(), err)
				continue
			}
			placedSpots = append(placedSpots, bs)
			built++
		}

		// Phase 3: verify and repair any placed spot whose under-block or note block reverted.
		for pass := 0; pass < 2 && ctx.Err() == nil && len(placedSpots) > 0; pass++ {
			select {
			case <-ctx.Done():
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				return
			case <-time.After(100 * time.Millisecond):
			}
			var repair []struct {
				pos  protocol.BlockPos
				inst int
			}
			for _, bs := range placedSpots {
				under := protocol.BlockPos{bs.pos.X(), bs.pos.Y() - 1, bs.pos.Z()}
				uName, uKnown := b.blockNameAt(under)
				if !uKnown || isAirBlockName(uName) || notefloor.InstrumentFromUnderBlock(uName) != bs.inst {
					repair = append(repair, bs)
					continue
				}
				if cName, cKnown := b.blockNameAt(bs.pos); !cKnown || (cName != "noteblock" && cName != "note_block") {
					repair = append(repair, bs)
				}
			}
			if len(repair) == 0 {
				break
			}
			b.reply(fmt.Sprintf("[NoteFloor] Repairing %d block(s) (pass %d)...", len(repair), pass+1))
			for _, bs := range repair {
				if ctx.Err() != nil {
					b.returnToOriginIfMoved(ctx, origin, movedAny)
					return
				}
				if moved, ok := b.ensureReachableForBuild(ctx, bs.pos, origin); ok {
					movedAny = movedAny || moved
				}
				if err := b.buildNoteBlockSpot(ctx, bs.pos, bs.inst); err != nil {
					b.returnToOriginIfMoved(ctx, origin, movedAny)
					b.reply(fmt.Sprintf("[NoteFloor] Repair failed at (%d,%d,%d): %v", bs.pos.X(), bs.pos.Y(), bs.pos.Z(), err))
					return
				}
			}
		}
		b.returnToOriginIfMoved(ctx, origin, movedAny)

		if refreshed, err := b.scanNoteFloorBlocks(8); err == nil {
			b.mu.Lock()
			b.noteFloorBlocks = refreshed
			b.noteFloorMap = nil
			b.noteFloorMultiMap = nil
			b.mu.Unlock()
		}
		b.reply(fmt.Sprintf("[NoteFloor] Built %d/%d note block(s) for %s.", built, totalReq, label))
	})
}
