package bot

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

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
	if name, ok := b.blockNameAt(pos); ok && (name == "" || name == "air") {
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
		if name, ok := b.blockNameAt(pos); ok && (name == "" || name == "air") {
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
	return ok && (name == "" || name == "air")
}

func (b *Bot) selectBlockForBuild(matchFn func(cleanName string) bool) (string, bool) {
	return b.selectInventoryItem(func(clean string, item protocol.ItemInstance) bool {
		return isPlaceableBlockItem(clean, item) && matchFn(clean)
	}, 50*time.Millisecond)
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
		case <-time.After(150 * time.Millisecond):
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
			case <-time.After(150 * time.Millisecond):
			}
			if cur, known := b.blockNameAt(pos); known && matchFn(cur) {
				return nil
			}
			return fmt.Errorf("place failed at (%d,%d,%d)", pos.X(), pos.Y(), pos.Z())
		}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(100 * time.Millisecond):
	}
	return nil
}

func (b *Bot) buildNoteBlockSpot(ctx context.Context, pos protocol.BlockPos, inst int) error {
	above := protocol.BlockPos{pos.X(), pos.Y() + 1, pos.Z()}
	if name, ok := b.blockNameAt(above); ok && name != "" && name != "air" {
		if !b.breakBlockWait(ctx, above) {
			return fmt.Errorf("failed clearing block above (%d,%d,%d)", above.X(), above.Y(), above.Z())
		}
	}

	under := protocol.BlockPos{pos.X(), pos.Y() - 1, pos.Z()}
	underName, underKnown := b.blockNameAt(under)
	needUnderReplace := !underKnown || underName == "" || underName == "air" ||
		notefloor.InstrumentFromUnderBlock(underName) != inst

	if needUnderReplace {
		if curName, ok := b.blockNameAt(pos); ok && curName != "" && curName != "air" && curName != "noteblock" && curName != "note_block" {
			if !b.breakBlockWait(ctx, pos) {
				return fmt.Errorf("failed breaking (%d,%d,%d)", pos.X(), pos.Y(), pos.Z())
			}
		}
		if underKnown && underName != "" && underName != "air" {
			if !b.breakBlockWait(ctx, under) {
				return fmt.Errorf("failed breaking under-block (%d,%d,%d)", under.X(), under.Y(), under.Z())
			}
		}
		if inst == 3 {
			support := protocol.BlockPos{pos.X(), pos.Y() - 2, pos.Z()}
			if supName, supKnown := b.blockNameAt(support); !supKnown || supName == "" || supName == "air" {
				supportMatch := func(clean string) bool {
					return clean != "noteblock" && clean != "note_block" && !notefloor.IsGravityBlock(clean)
				}
				if err := b.placeBlockWithMatch(ctx, support, supportMatch, "solid support block"); err != nil {
					return fmt.Errorf("%s (%v)", notefloor.InstrumentName(inst), err)
				}
			}
		}
		underMatch := func(clean string) bool {
			if clean == "noteblock" || clean == "note_block" {
				return false
			}
			return notefloor.InstrumentFromUnderBlock(clean) == inst
		}
		if err := b.placeBlockWithMatch(ctx, under, underMatch, fmt.Sprintf("%s (%s) block", notefloor.InstrumentName(inst), notefloor.InstrumentUnderBlock(inst))); err != nil {
			return err
		}
	}

	curName, curKnown := b.blockNameAt(pos)
	if !curKnown || (curName != "noteblock" && curName != "note_block") {
		if curKnown && curName != "" && curName != "air" {
			if !b.breakBlockWait(ctx, pos) {
				return fmt.Errorf("failed breaking (%d,%d,%d)", pos.X(), pos.Y(), pos.Z())
			}
		}
		nbMatch := func(clean string) bool {
			return clean == "noteblock" || clean == "note_block"
		}
		if err := b.placeBlockWithMatch(ctx, pos, nbMatch, "noteblock"); err != nil {
			return err
		}
	}
	return nil
}

func (b *Bot) startNoteFloorBuild(args []string) {
	type buildReq struct {
		inst  int
		count int
	}
	var reqs []buildReq
	var label string

	if len(args) == 2 {
		if inst, ok := notefloor.ParseInstrumentArg(args[0]); ok {
			if cnt, err := strconv.Atoi(args[1]); err == nil && cnt > 0 {
				reqs = []buildReq{{inst: inst, count: cnt}}
				label = fmt.Sprintf("%s x%d", notefloor.InstrumentName(inst), cnt)
			}
		}
	}

	var song notefloor.Song
	isSong := len(reqs) == 0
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
		existing, err := b.scanNoteFloorBlocks(5)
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
		maxReach := float32(5.5)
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
				if n.Inst >= 0 && n.Inst <= 15 {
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

		if len(reqs) == 0 {
			b.reply(fmt.Sprintf("[NoteFloor] Build (%s): all required instruments already exist.", label))
			return
		}

		// Collect candidate spots at floorY within reach, preferring empty air spots,
		// then surplus existing noteblocks whose instrument exceeds what the song needs.
		type candSpot struct {
			pos  protocol.BlockPos
			dist float32
		}
		var airSpots, surplusSpots []candSpot
		for dx := int32(-6); dx <= 6; dx++ {
			for dz := int32(-6); dz <= 6; dz++ {
				x := bx + dx
				z := bz + dz
				if x == bx && z == bz {
					continue
				}
				pos := protocol.BlockPos{x, floorY, z}
				center := mgl32.Vec3{float32(x) + 0.5, float32(floorY) + 0.5, float32(z) + 0.5}
				diff := center.Sub(eyePos)
				dist := float32(math.Sqrt(float64(diff.Dot(diff))))
				if dist > maxReach {
					continue
				}
				name, known := b.blockNameAt(pos)
				if known && (name == "" || name == "air") {
					airSpots = append(airSpots, candSpot{pos: pos, dist: dist})
				} else if existingMap[pos] && isSong {
					inst := blockInst[pos]
					if haveByInst[inst] > needByInst[inst] {
						surplusSpots = append(surplusSpots, candSpot{pos: pos, dist: dist})
					}
				}
			}
		}
		sort.Slice(airSpots, func(i, j int) bool { return airSpots[i].dist < airSpots[j].dist })
		sort.Slice(surplusSpots, func(i, j int) bool { return surplusSpots[i].dist < surplusSpots[j].dist })

		// Also include any surplus noteblocks in `existing` on other Y levels if needed.
		seenSpot := make(map[protocol.BlockPos]bool, len(airSpots)+len(surplusSpots))
		for _, s := range airSpots {
			seenSpot[s.pos] = true
		}
		for _, s := range surplusSpots {
			seenSpot[s.pos] = true
		}
		var extraSurplus []candSpot
		for _, pos := range existing {
			if seenSpot[pos] || !isSong {
				continue
			}
			inst := blockInst[pos]
			if haveByInst[inst] > needByInst[inst] {
				center := mgl32.Vec3{float32(pos.X()) + 0.5, float32(pos.Y()) + 0.5, float32(pos.Z()) + 0.5}
				diff := center.Sub(eyePos)
				dist := float32(math.Sqrt(float64(diff.Dot(diff))))
				extraSurplus = append(extraSurplus, candSpot{pos: pos, dist: dist})
			}
		}
		sort.Slice(extraSurplus, func(i, j int) bool { return extraSurplus[i].dist < extraSurplus[j].dist })

		spots := append(airSpots, surplusSpots...)
		spots = append(spots, extraSurplus...)
		spotIdx := 0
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
		b.reply(fmt.Sprintf("[NoteFloor] Building %d note block(s) for %s at Y=%d...", totalReq, label, floorY))

		for _, req := range reqs {
			for c := 0; c < req.count; c++ {
				var chosen protocol.BlockPos
				found := false
				for spotIdx < len(spots) {
					cand := spots[spotIdx]
					spotIdx++
					if existingMap[cand.pos] && isSong {
						curInst := blockInst[cand.pos]
						if haveByInst[curInst] <= needByInst[curInst] {
							continue
						}
						haveByInst[curInst]--
					}
					chosen = cand.pos
					found = true
					break
				}
				if !found {
					b.reply(fmt.Sprintf("[NoteFloor] Build stopped after %d/%d block(s): no more reachable floor spots at Y=%d.",
						len(builtSpots), totalReq, floorY))
					return
				}
				existingMap[chosen] = true
				blockInst[chosen] = req.inst
				haveByInst[req.inst]++
				builtSpots = append(builtSpots, struct {
					pos  protocol.BlockPos
					inst int
				}{pos: chosen, inst: req.inst})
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
			if name, ok := b.blockNameAt(above); ok && name != "" && name != "air" {
				aboveSolid = true
			}
			underName, underKnown := b.blockNameAt(under)
			needUnderBreak := underKnown && underName != "" && underName != "air" && notefloor.InstrumentFromUnderBlock(underName) != bs.inst
			curName, curKnown := b.blockNameAt(bs.pos)
			needPosBreak := curKnown && curName != "" && curName != "air" && curName != "noteblock" && curName != "note_block"
			if !aboveSolid && !needUnderBreak && !needPosBreak {
				continue
			}
			if moved, ok := b.ensureReachableForNoteBlock(ctx, bs.pos, origin); ok {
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

		// Phase 2: place all new under-blocks and any missing note blocks.
		for _, bs := range builtSpots {
			if ctx.Err() != nil {
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				return
			}
			if moved, ok := b.ensureReachableForNoteBlock(ctx, bs.pos, origin); ok {
				movedAny = movedAny || moved
			} else if ctx.Err() != nil {
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				return
			} else {
				movedAny = movedAny || moved
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				b.reply(fmt.Sprintf("[NoteFloor] Build stopped after %d/%d block(s): could not reach (%d,%d,%d).",
					built, totalReq, bs.pos.X(), bs.pos.Y(), bs.pos.Z()))
				return
			}
			if err := b.buildNoteBlockSpot(ctx, bs.pos, bs.inst); err != nil {
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				b.reply(fmt.Sprintf("[NoteFloor] Build stopped after %d/%d block(s): %v", built, totalReq, err))
				return
			}
			built++
		}

		// Phase 3: verify and repair any spot whose under-block or note block reverted.
		for pass := 0; pass < 2 && ctx.Err() == nil && len(builtSpots) > 0; pass++ {
			select {
			case <-ctx.Done():
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				return
			case <-time.After(200 * time.Millisecond):
			}
			var repair []struct {
				pos  protocol.BlockPos
				inst int
			}
			for _, bs := range builtSpots {
				under := protocol.BlockPos{bs.pos.X(), bs.pos.Y() - 1, bs.pos.Z()}
				uName, uKnown := b.blockNameAt(under)
				if !uKnown || uName == "" || uName == "air" || notefloor.InstrumentFromUnderBlock(uName) != bs.inst {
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
				if moved, ok := b.ensureReachableForNoteBlock(ctx, bs.pos, origin); ok {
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

		if refreshed, err := b.scanNoteFloorBlocks(5); err == nil {
			b.mu.Lock()
			b.noteFloorBlocks = refreshed
			b.noteFloorMap = nil
			b.noteFloorMultiMap = nil
			b.mu.Unlock()
		}
		b.reply(fmt.Sprintf("[NoteFloor] Built %d/%d note block(s) for %s.", built, totalReq, label))
	})
}
