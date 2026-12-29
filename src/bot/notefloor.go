package bot

import (
	"context"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"bebot/src/config"
	"bebot/src/notefloor"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

func (b *Bot) runNoteFloorTask(withSeek bool, fn func(ctx context.Context, seekCh <-chan time.Duration)) {
	b.stopNoteFloor()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var seekCh chan time.Duration
	var pauseCh chan bool
	if withSeek {
		seekCh = make(chan time.Duration, 4)
		pauseCh = make(chan bool, 4)
	}
	b.mu.Lock()
	b.noteFloorGen++
	myGen := b.noteFloorGen
	b.noteFloorCancel = cancel
	b.noteFloorDone = done
	b.noteFloorSeekCh = seekCh
	b.noteFloorPauseCh = pauseCh
	b.noteFloorPaused = false
	b.noteFloorPausedAt = time.Time{}
	b.mu.Unlock()

	go func() {
		defer func() {
			cancel()
			b.mu.Lock()
			if b.noteFloorGen == myGen {
				b.noteFloorCancel = nil
				b.noteFloorDone = nil
				b.noteFloorSeekCh = nil
				b.noteFloorPauseCh = nil
				b.noteFloorPaused = false
				b.noteFloorPausedAt = time.Time{}
			}
			b.mu.Unlock()
			close(done)
		}()
		fn(ctx, seekCh)
	}()
}

func (b *Bot) stopNoteFloor() bool {
	b.mu.Lock()
	cancel := b.noteFloorCancel
	done := b.noteFloorDone
	player := b.noteFloorPlayer
	if cancel != nil {
		b.noteFloorGen++
		b.noteFloorCancel = nil
		b.noteFloorDone = nil
		b.noteFloorSeekCh = nil
		b.noteFloorPauseCh = nil
	}
	b.noteFloorPlayer = nil
	b.noteFloorPaused = false
	b.noteFloorPausedAt = time.Time{}
	b.noteLeftQueue = nil
	b.mu.Unlock()
	if player != nil {
		player.closeDone()
	}
	if cancel != nil {
		cancel()
		if done != nil {
			select {
			case <-done:
			case <-time.After(500 * time.Millisecond):
			}
		}
		return true
	}
	return false
}

func (b *Bot) noteBlockInstrumentAt(pos protocol.BlockPos) int {
	under := protocol.BlockPos{pos.X(), pos.Y() - 1, pos.Z()}
	b.mu.Lock()
	cc := b.chunkCache
	reg := b.blockRegistry
	rid, ok := b.blockRuntimeIDs[under]
	b.mu.Unlock()
	if !ok && cc != nil && cc.IsEnabled() {
		rid, ok = cc.BlockAt(under)
	}
	if !ok || reg == nil || !reg.IsLoaded() {
		return 0
	}
	name, ok := reg.ResolveName(rid)
	if !ok {
		return 0
	}
	return notefloor.InstrumentFromUnderBlock(name)
}

func (b *Bot) scanNoteFloorBlocks(radius int) ([]protocol.BlockPos, error) {
	if radius <= 0 {
		radius = 5
	}
	if radius > 7 {
		radius = 7
	}

	b.mu.Lock()
	eyePos := b.pos
	cc := b.chunkCache
	reg := b.blockRegistry
	maxReach := float32(7.5)
	if b.gameMode == 1 || b.gameMode == 4 {
		maxReach = 7.5
	}
	b.mu.Unlock()

	if cc == nil || !cc.IsEnabled() {
		return nil, fmt.Errorf("chunk cache not loaded (run 'chunk load' first or use 'notefloor set <x1 y1 z1> <x2 y2 z2>')")
	}
	if reg == nil || !reg.IsLoaded() {
		return nil, fmt.Errorf("block palette not loaded (run 'palette load' first)")
	}

	cx := int32(math.Floor(float64(eyePos.X())))
	cy := int32(math.Floor(float64(eyePos.Y())))
	cz := int32(math.Floor(float64(eyePos.Z())))
	r := int32(radius)

	type distBlock struct {
		pos  protocol.BlockPos
		dist float32
	}
	var found []distBlock
	for y := cy - r; y <= cy+r; y++ {
		for x := cx - r; x <= cx+r; x++ {
			for z := cz - r; z <= cz+r; z++ {
				pos := protocol.BlockPos{x, y, z}
				center := mgl32.Vec3{float32(x) + 0.5, float32(y) + 0.5, float32(z) + 0.5}
				diff := center.Sub(eyePos)
				dist := float32(math.Sqrt(float64(diff.Dot(diff))))
				if dist > maxReach {
					continue
				}
				rid, ok := cc.BlockAt(pos)
				if !ok {
					continue
				}
				name, ok := reg.ResolveName(rid)
				if !ok {
					continue
				}
				clean := strings.TrimPrefix(strings.ToLower(name), "minecraft:")
				if clean == "noteblock" || clean == "note_block" {
					found = append(found, distBlock{pos: pos, dist: dist})
				}
			}
		}
	}

	sort.Slice(found, func(i, j int) bool {
		if found[i].dist != found[j].dist {
			return found[i].dist < found[j].dist
		}
		if found[i].pos.Y() != found[j].pos.Y() {
			return found[i].pos.Y() < found[j].pos.Y()
		}
		if found[i].pos.X() != found[j].pos.X() {
			return found[i].pos.X() < found[j].pos.X()
		}
		return found[i].pos.Z() < found[j].pos.Z()
	})

	blocks := make([]protocol.BlockPos, len(found))
	for i, fb := range found {
		blocks[i] = fb.pos
	}
	return blocks, nil
}

func (b *Bot) ensureNoteFloorBlocks() ([]protocol.BlockPos, error) {
	b.mu.Lock()
	blocks := append([]protocol.BlockPos(nil), b.noteFloorBlocks...)
	b.mu.Unlock()
	if len(blocks) > 0 {
		return blocks, nil
	}
	scanned, err := b.scanNoteFloorBlocks(8)
	if err != nil {
		return nil, err
	}
	if len(scanned) == 0 {
		return nil, fmt.Errorf("no note blocks found within reach")
	}
	b.mu.Lock()
	b.noteFloorBlocks = append([]protocol.BlockPos(nil), scanned...)
	b.mu.Unlock()
	return scanned, nil
}

func (b *Bot) snapshotNoteBlockPitches() map[protocol.BlockPos]int {
	b.mu.Lock()
	out := make(map[protocol.BlockPos]int, len(b.noteBlockPitches))
	for pos, p := range b.noteBlockPitches {
		out[pos] = p
	}
	b.mu.Unlock()
	return out
}

func (b *Bot) tuneNoteFloorMono(ctx context.Context, song notefloor.Song, unsafe bool) (map[int]protocol.BlockPos, []int, error) {
	return b.tuneNoteFloorMonoMode(ctx, song, unsafe, false)
}

func (b *Bot) tuneNoteFloorMonoMode(ctx context.Context, song notefloor.Song, unsafe, turbo bool) (map[int]protocol.BlockPos, []int, error) {
	blocks, err := b.ensureNoteFloorBlocks()
	if err != nil {
		return nil, nil, err
	}
	b.mu.Lock()
	existingMap := make(map[int]protocol.BlockPos, len(b.noteFloorMap))
	for k, v := range b.noteFloorMap {
		existingMap[k] = v
	}
	b.mu.Unlock()
	knownPitches := b.snapshotNoteBlockPitches()

	result, usedBlocks, stillNeed := notefloor.PlanMonoReuse(song.UsedPitches, blocks, existingMap, knownPitches)

	origin := b.computeNoteFloorOrigin(blocks)
	movedAny := false
	var skipped []int
	var turboJobs []noteFloorTuneJob
	availIdx := 0
	for _, p := range stillNeed {
		if ctx.Err() != nil {
			b.returnToOriginIfMoved(ctx, origin, movedAny)
			return nil, nil, ctx.Err()
		}
		tuned := false
		for availIdx < len(blocks) {
			if ctx.Err() != nil {
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				return nil, nil, ctx.Err()
			}
			for availIdx < len(blocks) && usedBlocks[blocks[availIdx]] {
				availIdx++
			}
			if availIdx >= len(blocks) {
				break
			}
			pos := blocks[availIdx]
			availIdx++
			usedBlocks[pos] = true

			if moved, ok := b.ensureReachableForNoteBlock(ctx, pos, origin); ok {
				movedAny = movedAny || moved
			} else if ctx.Err() != nil {
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				return nil, nil, ctx.Err()
			} else {
				movedAny = movedAny || moved
				continue
			}
			if turbo {
				turboJobs = append(turboJobs, noteFloorTuneJob{pos: pos, targetPitch: p})
				result[p] = pos
				tuned = true
				break
			}
			if err := b.tuneSingleBlockToPitch(ctx, pos, p, unsafe); err != nil {
				if ctx.Err() != nil {
					b.returnToOriginIfMoved(ctx, origin, movedAny)
					return nil, nil, err
				}
				log.Printf("bebot: [NoteFloor] mono tune skip (%d,%d,%d): %v\n", pos.X(), pos.Y(), pos.Z(), err)
				continue
			}
			result[p] = pos
			tuned = true
			break
		}
		if !tuned {
			skipped = append(skipped, p)
		}
	}
	if turbo && len(turboJobs) > 0 {
		if err := b.tuneNoteBlocksTurbo(ctx, turboJobs); err != nil {
			b.returnToOriginIfMoved(ctx, origin, movedAny)
			return nil, nil, err
		}
	}
	b.returnToOriginIfMoved(ctx, origin, movedAny)

	b.mu.Lock()
	b.noteFloorMap = result
	b.mu.Unlock()
	return result, skipped, nil
}

func (b *Bot) tuneNoteFloorMultiple(ctx context.Context, song notefloor.Song, unsafe bool) (map[uint32]protocol.BlockPos, []notefloor.Note, error) {
	return b.tuneNoteFloorMultipleMode(ctx, song, unsafe, false)
}

func (b *Bot) tuneNoteFloorMultipleMode(ctx context.Context, song notefloor.Song, unsafe, turbo bool) (map[uint32]protocol.BlockPos, []notefloor.Note, error) {
	blocks, err := b.ensureNoteFloorBlocks()
	if err != nil {
		return nil, nil, err
	}

	byInst := make(map[int][]protocol.BlockPos)
	blockInst := make(map[protocol.BlockPos]int, len(blocks))
	for _, pos := range blocks {
		inst := b.noteBlockInstrumentAt(pos)
		byInst[inst] = append(byInst[inst], pos)
		blockInst[pos] = inst
	}

	b.mu.Lock()
	existingMulti := make(map[uint32]protocol.BlockPos, len(b.noteFloorMultiMap))
	for k, v := range b.noteFloorMultiMap {
		existingMulti[k] = v
	}
	b.mu.Unlock()
	knownPitches := b.snapshotNoteBlockPitches()

	result, usedBlocks, stillNeed := notefloor.PlanMultipleReuse(song.UsedNotes, blocks, blockInst, existingMulti, knownPitches)

	origin := b.computeNoteFloorOrigin(blocks)
	movedAny := false
	var skipped []notefloor.Note
	var turboJobs []noteFloorTuneJob
	instCursor := make(map[int]int)
	for _, n := range stillNeed {
		if ctx.Err() != nil {
			b.returnToOriginIfMoved(ctx, origin, movedAny)
			return nil, nil, ctx.Err()
		}
		cands := byInst[n.Inst]
		idx := instCursor[n.Inst]
		tuned := false
		for idx < len(cands) {
			if ctx.Err() != nil {
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				return nil, nil, ctx.Err()
			}
			for idx < len(cands) && usedBlocks[cands[idx]] {
				idx++
			}
			instCursor[n.Inst] = idx
			if idx >= len(cands) {
				break
			}
			pos := cands[idx]
			idx++
			instCursor[n.Inst] = idx
			usedBlocks[pos] = true

			if moved, ok := b.ensureReachableForNoteBlock(ctx, pos, origin); ok {
				movedAny = movedAny || moved
			} else if ctx.Err() != nil {
				b.returnToOriginIfMoved(ctx, origin, movedAny)
				return nil, nil, ctx.Err()
			} else {
				movedAny = movedAny || moved
				continue
			}
			if turbo {
				turboJobs = append(turboJobs, noteFloorTuneJob{pos: pos, targetPitch: n.Pitch})
				result[notefloor.NoteKey(n.Inst, n.Pitch)] = pos
				tuned = true
				break
			}
			if err := b.tuneSingleBlockToPitch(ctx, pos, n.Pitch, unsafe); err != nil {
				if ctx.Err() != nil {
					b.returnToOriginIfMoved(ctx, origin, movedAny)
					return nil, nil, err
				}
				log.Printf("bebot: [NoteFloor] multi tune skip (%d,%d,%d): %v\n", pos.X(), pos.Y(), pos.Z(), err)
				continue
			}
			result[notefloor.NoteKey(n.Inst, n.Pitch)] = pos
			tuned = true
			break
		}
		if !tuned {
			skipped = append(skipped, n)
		}
	}
	if turbo && len(turboJobs) > 0 {
		if err := b.tuneNoteBlocksTurbo(ctx, turboJobs); err != nil {
			b.returnToOriginIfMoved(ctx, origin, movedAny)
			return nil, nil, err
		}
	}
	b.returnToOriginIfMoved(ctx, origin, movedAny)

	b.mu.Lock()
	b.noteFloorMultiMap = result
	b.mu.Unlock()
	return result, skipped, nil
}

func (b *Bot) tuneSingleBlockToPitch(ctx context.Context, pos protocol.BlockPos, targetPitch int, unsafe bool) error {
	curPitch, known := b.readNoteBlockPitch(pos)
	if !known {
		if !b.clickNoteBlock(pos) {
			return fmt.Errorf("no BlockEvent/BlockActorData from noteblock at (%d, %d, %d)", pos.X(), pos.Y(), pos.Z())
		}
		curPitch, known = b.readNoteBlockPitch(pos)
		if !known {
			return fmt.Errorf("could not read pitch at (%d, %d, %d)", pos.X(), pos.Y(), pos.Z())
		}
	}
	if curPitch == targetPitch {
		return nil
	}

	if unsafe {
		needed := (targetPitch - curPitch + 25) % 25
		b.mu.Lock()
		c := b.conn
		if c == nil {
			b.mu.Unlock()
			return fmt.Errorf("not connected")
		}
		if b.noteBlockUpdated == nil {
			b.noteBlockUpdated = make(chan protocol.BlockPos, 32)
		}
		nbCh := b.noteBlockUpdated
		for len(nbCh) > 0 {
			<-nbCh
		}
		posCopy := pos
		b.noteBlockWaitPos = &posCopy
		b.mu.Unlock()

		for i := 0; i < needed; i++ {
			b.sendNoteBlockClick(pos, false)
		}
		_ = c.Flush()

		deadline := time.Now().Add(300 * time.Millisecond)
		for time.Now().Before(deadline) {
			if p, ok := b.readNoteBlockPitch(pos); ok && p == targetPitch {
				break
			}
			rem := time.Until(deadline)
			if rem <= 0 {
				break
			}
			select {
			case <-ctx.Done():
				b.mu.Lock()
				b.noteBlockWaitPos = nil
				b.mu.Unlock()
				return ctx.Err()
			case <-nbCh:
			case <-time.After(rem):
			}
		}
		b.mu.Lock()
		if b.noteBlockWaitPos != nil && *b.noteBlockWaitPos == pos {
			b.noteBlockWaitPos = nil
		}
		b.mu.Unlock()
		return nil
	}

	for i := 0; i < 25; i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !b.clickNoteBlock(pos) && !b.clickNoteBlock(pos) {
			return fmt.Errorf("timeout tuning (%d, %d, %d)", pos.X(), pos.Y(), pos.Z())
		}
		if p, ok := b.readNoteBlockPitch(pos); ok && p == targetPitch {
			return nil
		}
	}
	return nil
}

func (b *Bot) analyseNoteFloorSong(songPath string, doScan bool) {
	song, err := notefloor.LoadSong(songPath)
	if err != nil {
		b.reply("[NoteFloor] Failed to load song: " + err.Error())
		return
	}

	byInst := make(map[int][]int)
	var insts []int
	for _, n := range song.UsedNotes {
		if _, exists := byInst[n.Inst]; !exists {
			insts = append(insts, n.Inst)
		}
		byInst[n.Inst] = append(byInst[n.Inst], n.Pitch)
	}
	sort.Ints(insts)

	b.reply(fmt.Sprintf("[NoteFloor] %q | %.2f TPS | %d events | mono needs %d block(s) | multiple needs %d block(s)",
		song.Name, song.TempoTPS, len(song.Events), len(song.UsedPitches), len(song.UsedNotes)))

	var parts []string
	for _, inst := range insts {
		ps := byInst[inst]
		sort.Ints(ps)
		pStrs := make([]string, len(ps))
		for i, p := range ps {
			pStrs[i] = strconv.Itoa(p)
		}
		parts = append(parts, fmt.Sprintf("%s(%d, under=%s) x%d [%s]",
			notefloor.InstrumentName(inst), inst, notefloor.InstrumentUnderBlock(inst), len(ps), strings.Join(pStrs, ",")))
	}
	if len(parts) > 0 {
		b.reply("[NoteFloor] Instruments: " + strings.Join(parts, " | "))
	}

	if !doScan {
		return
	}

	blocks, err := b.scanNoteFloorBlocks(8)
	if err != nil {
		b.reply("[NoteFloor] Scan failed: " + err.Error())
		return
	}

	haveByInst := make(map[int]int)
	for _, pos := range blocks {
		haveByInst[b.noteBlockInstrumentAt(pos)]++
	}

	totalMissing := 0
	vanillaNeeded := 0
	customIgnored := 0
	var missingParts []string
	for _, inst := range insts {
		need := len(byInst[inst])
		if inst < 0 || inst > notefloor.MaxInstrumentID() {
			customIgnored += need
			continue
		}
		vanillaNeeded += need
		have := haveByInst[inst]
		if have < need {
			missing := need - have
			totalMissing += missing
			missingParts = append(missingParts, fmt.Sprintf("%s(%s) +%d (%d/%d)",
				notefloor.InstrumentName(inst), notefloor.InstrumentUnderBlock(inst), missing, have, need))
		}
	}

	customNote := ""
	if customIgnored > 0 {
		customNote = fmt.Sprintf(" (%d custom >%d ignored)", customIgnored, notefloor.MaxInstrumentID())
	}
	if totalMissing == 0 {
		b.reply(fmt.Sprintf("[NoteFloor] Scan (%d blocks): all %d required note(s) covered (0 to add)%s.",
			len(blocks), vanillaNeeded, customNote))
	} else {
		b.reply(fmt.Sprintf("[NoteFloor] Scan (%d blocks): need to add %d block(s)%s: %s",
			len(blocks), totalMissing, customNote, strings.Join(missingParts, " | ")))
	}
}

func (b *Bot) listNoteFloorSongs(dir string) ([]string, error) {
	files, err := notefloor.ListSongs(dir)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.noteFloorList = append([]string(nil), files...)
	b.mu.Unlock()
	return files, nil
}

// resolveNoteFloorSongArgs resolves `<dir> <1-based-number>` or `<1-based-number>`
// (from the last `notefloor list`) into a concrete file path and remaining flags.
func (b *Bot) resolveNoteFloorSongArgs(args []string) (string, []string, bool, error) {
	if len(args) == 0 {
		return "", nil, false, nil
	}
	first := strings.Trim(args[0], "\"'")
	if len(args) >= 2 {
		if idx, err := strconv.Atoi(strings.TrimSpace(args[1])); err == nil && idx >= 1 {
			if info, statErr := os.Stat(first); statErr == nil && info.IsDir() {
				files, listErr := b.listNoteFloorSongs(first)
				if listErr != nil {
					return "", nil, false, listErr
				}
				if idx > len(files) {
					return "", nil, false, fmt.Errorf("index %d out of range (1..%d in %q)", idx, len(files), first)
				}
				return files[idx-1], args[2:], true, nil
			}
		}
	}
	if idx, err := strconv.Atoi(strings.TrimSpace(first)); err == nil && idx >= 1 {
		b.mu.Lock()
		cached := append([]string(nil), b.noteFloorList...)
		b.mu.Unlock()
		if len(cached) > 0 {
			if idx > len(cached) {
				return "", nil, false, fmt.Errorf("index %d out of range (1..%d from last list)", idx, len(cached))
			}
			return cached[idx-1], args[1:], true, nil
		}
	}
	return "", args, false, nil
}

// noteFloorCmd handles:
//
//	notefloor scan [radius]
//	notefloor set <x1 y1 z1> <x2 y2 z2>
//	notefloor mode <mono|multiple>
//	notefloor layout <v1|v2>
//	notefloor list [dir]
//	notefloor analyse <path | dir num> [scan]
//	notefloor build <path | dir num | inst count>
//	notefloor tune <path | dir num> [mono|multiple] [unsafe]
//	notefloor play <path | dir num> [mono|multiple] [unsafe] [tps] [loop]
//	notefloor ff <seconds|duration>
//	notefloor status
//	notefloor stop
func isNoteFloorSubcommand(s string) bool {
	switch s {
	case "stop", "cancel", "pause", "resume", "unpause", "mode", "layout", "status", "scan", "set", "list",
		"ff", "fastforward", "fast-forward", "seek", "skip",
		"analyse", "analyze", "build", "create", "setup",
		"queue", "playlist", "q", "tune", "play":
		return true
	}
	return false
}

// normalizeNoteFloorTrailingAction lets users write either
// `notefloor <build|play|tune|analyse> <path> [opts...]` or
// `notefloor <path> <build|play|tune|analyse> [opts...]`.
func normalizeNoteFloorTrailingAction(args []string) []string {
	if len(args) < 2 || isNoteFloorSubcommand(strings.ToLower(args[0])) {
		return args
	}
	for i := 1; i < len(args); i++ {
		tok := strings.ToLower(strings.TrimSpace(args[i]))
		switch tok {
		case "build", "create", "setup", "play", "tune", "analyse", "analyze":
			out := make([]string, 0, len(args))
			out = append(out, args[i])
			out = append(out, args[:i]...)
			out = append(out, args[i+1:]...)
			return out
		}
	}
	return args
}

func (b *Bot) noteFloorCmd(args []string) {
	if len(args) == 0 {
		b.reply("Usage: notefloor <scan|set|mode|layout|list|analyse|build|tune|play|pause|resume|queue|ff|status|stop> ...")
		return
	}

	args = normalizeNoteFloorTrailingAction(args)
	sub := strings.ToLower(args[0])
	switch sub {
	case "stop", "cancel":
		if b.stopNoteFloor() {
			b.reply("[NoteFloor] Stopped.")
		} else {
			b.reply("[NoteFloor] Not running.")
		}
	case "pause":
		b.mu.Lock()
		active := b.noteFloorCancel != nil
		state := b.noteFloorState
		player := b.noteFloorPlayer
		pauseCh := b.noteFloorPauseCh
		paused := b.noteFloorPaused
		if !active || (state != "playing" && state != "paused") {
			b.mu.Unlock()
			b.reply("[NoteFloor] Not playing.")
			return
		}
		if paused || (player != nil && player.paused) {
			b.mu.Unlock()
			b.reply("[NoteFloor] Already paused (use 'nf resume').")
			return
		}
		b.noteFloorPaused = true
		b.noteFloorPausedAt = time.Now()
		b.noteFloorState = "paused"
		if player != nil {
			player.paused = true
			b.mu.Unlock()
			b.reply("[NoteFloor] Paused.")
			return
		}
		b.mu.Unlock()
		if pauseCh == nil {
			b.reply("[NoteFloor] Not playing.")
			return
		}
		select {
		case pauseCh <- true:
			b.reply("[NoteFloor] Paused.")
		default:
			b.reply("[NoteFloor] Pause busy, try again.")
		}
	case "resume", "unpause":
		b.mu.Lock()
		active := b.noteFloorCancel != nil
		state := b.noteFloorState
		player := b.noteFloorPlayer
		pauseCh := b.noteFloorPauseCh
		paused := b.noteFloorPaused
		pausedAt := b.noteFloorPausedAt
		if !active || (state != "playing" && state != "paused") {
			b.mu.Unlock()
			b.reply("[NoteFloor] Not playing.")
			return
		}
		if !paused && (player == nil || !player.paused) {
			b.mu.Unlock()
			b.reply("[NoteFloor] Not paused.")
			return
		}
		b.noteFloorPaused = false
		b.noteFloorPausedAt = time.Time{}
		b.noteFloorState = "playing"
		if !pausedAt.IsZero() && !b.noteFloorStartedAt.IsZero() {
			b.noteFloorStartedAt = b.noteFloorStartedAt.Add(time.Since(pausedAt))
		}
		if player != nil {
			player.paused = false
			b.mu.Unlock()
			b.reply("[NoteFloor] Resumed.")
			return
		}
		b.mu.Unlock()
		if pauseCh == nil {
			b.reply("[NoteFloor] Not playing.")
			return
		}
		select {
		case pauseCh <- false:
			b.reply("[NoteFloor] Resumed.")
		default:
			b.reply("[NoteFloor] Resume busy, try again.")
		}
	case "layout":
		if len(args) < 2 {
			b.mu.Lock()
			l := b.noteFloorLayout
			cfg := b.cfg
			b.mu.Unlock()
			if l == "" {
				l = config.NoteFloorLayout(cfg)
			}
			if l == "v2" {
				b.reply("[NoteFloor] Layout: v2 (walkable 4-gap: Y=60, 63, 67, 70 relative to feet; 2-block gap to move).")
			} else {
				b.reply("[NoteFloor] Layout: v1 (boxed 3-gap: Y=62, 65, 68, 71 for max reach).")
			}
			return
		}
		l := strings.ToLower(strings.TrimSpace(args[1]))
		switch l {
		case "v1", "boxed", "default":
			b.mu.Lock()
			b.noteFloorLayout = "v1"
			b.mu.Unlock()
			b.reply("[NoteFloor] Layout set to v1 (boxed 3-gap, e.g. Y=62, 65, 68, 71).")
		case "v2", "walk", "walkable":
			b.mu.Lock()
			b.noteFloorLayout = "v2"
			b.mu.Unlock()
			b.reply("[NoteFloor] Layout set to v2 (walkable 4-gap, e.g. Y=60, 63, 67, 70; 2-block gap above feet layer).")
		default:
			b.reply("Usage: notefloor layout <v1|v2>")
		}
	case "mode":
		if len(args) < 2 {
			b.mu.Lock()
			m := b.noteFloorMode
			cfg := b.cfg
			b.mu.Unlock()
			if m == "" {
				m = config.NoteFloorMode(cfg)
			}
			b.reply(fmt.Sprintf("[NoteFloor] Mode: %s (use 'notefloor mode <mono|multiple>').", m))
			return
		}
		m := strings.ToLower(strings.TrimSpace(args[1]))
		if m == "multi" {
			m = "multiple"
		}
		if m != "mono" && m != "multiple" {
			b.reply("Usage: notefloor mode <mono|multiple>")
			return
		}
		b.mu.Lock()
		b.noteFloorMode = m
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[NoteFloor] Mode set to %s.", m))
	case "status":
		b.mu.Lock()
		nBlocks := len(b.noteFloorBlocks)
		nMap := len(b.noteFloorMap)
		nMulti := len(b.noteFloorMultiMap)
		mode := b.noteFloorMode
		cfg := b.cfg
		state := b.noteFloorState
		tunedSong := b.noteFloorTunedSong
		curSong := b.noteFloorCurrentSong
		startedAt := b.noteFloorStartedAt
		pausedAt := b.noteFloorPausedAt
		totalDur := b.noteFloorTotalDur
		player := b.noteFloorPlayer
		var nextSong string
		if len(b.noteFloorQueue) > 0 {
			nextSong = filepath.Base(b.noteFloorQueue[0].Path)
		}
		active := b.noteFloorCancel != nil
		b.mu.Unlock()
		if mode == "" {
			mode = config.NoteFloorMode(cfg)
		}
		if !active || state == "" {
			state = "idle"
		}
		if tunedSong == "" {
			tunedSong = "none"
		}
		if nextSong == "" {
			nextSong = "none"
		}
		formatMMSS := func(d time.Duration) string {
			if d < 0 {
				d = 0
			}
			sec := int(d.Round(time.Second) / time.Second)
			return fmt.Sprintf("%02d:%02d", sec/60, sec%60)
		}
		if state == "playing" || state == "paused" || state == "tuning" {
			var elapsed time.Duration
			if player != nil {
				elapsed = player.elapsed
			} else if !startedAt.IsZero() && state == "paused" && !pausedAt.IsZero() {
				elapsed = pausedAt.Sub(startedAt)
			} else if !startedAt.IsZero() && state == "playing" {
				elapsed = time.Since(startedAt)
			}
			if curSong == "" {
				curSong = tunedSong
			}
			b.reply(fmt.Sprintf("[NoteFloor] %s %q | %s / %s | next=%s | tuned=%q | mode=%s blocks=%d (mono=%d multi=%d)",
				state, curSong, formatMMSS(elapsed), formatMMSS(totalDur), nextSong, tunedSong, mode, nBlocks, nMap, nMulti))
		} else {
			b.reply(fmt.Sprintf("[NoteFloor] idle | tuned=%q | next=%s | mode=%s blocks=%d (mono=%d multi=%d)",
				tunedSong, nextSong, mode, nBlocks, nMap, nMulti))
		}
	case "scan":
		radius := 8
		if len(args) >= 2 {
			if r, err := strconv.Atoi(args[1]); err == nil && r > 0 {
				radius = r
			}
		}
		blocks, err := b.scanNoteFloorBlocks(radius)
		if err != nil {
			b.reply("[NoteFloor] Scan failed: " + err.Error())
			return
		}
		b.mu.Lock()
		b.noteFloorBlocks = blocks
		b.noteFloorMap = nil
		b.noteFloorMultiMap = nil
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[NoteFloor] Found %d note block(s) within reach.", len(blocks)))
	case "set":
		if len(args) < 7 {
			b.reply("Usage: notefloor set <x1 y1 z1> <x2 y2 z2>")
			return
		}
		nums := make([]int32, 6)
		for i := 0; i < 6; i++ {
			v, err := strconv.Atoi(args[i+1])
			if err != nil {
				b.reply("Usage: notefloor set <x1 y1 z1> <x2 y2 z2>")
				return
			}
			nums[i] = int32(v)
		}
		minX, maxX := nums[0], nums[3]
		if minX > maxX {
			minX, maxX = maxX, minX
		}
		minY, maxY := nums[1], nums[4]
		if minY > maxY {
			minY, maxY = maxY, minY
		}
		minZ, maxZ := nums[2], nums[5]
		if minZ > maxZ {
			minZ, maxZ = maxZ, minZ
		}
		b.mu.Lock()
		cc := b.chunkCache
		reg := b.blockRegistry
		b.mu.Unlock()
		filterNB := cc != nil && cc.IsEnabled() && reg != nil && reg.IsLoaded()
		var blocks []protocol.BlockPos
		for y := minY; y <= maxY; y++ {
			for x := minX; x <= maxX; x++ {
				for z := minZ; z <= maxZ; z++ {
					pos := protocol.BlockPos{x, y, z}
					if filterNB {
						if rid, ok := cc.BlockAt(pos); ok {
							if name, ok2 := reg.ResolveName(rid); ok2 {
								clean := strings.TrimPrefix(strings.ToLower(name), "minecraft:")
								if clean != "noteblock" && clean != "note_block" {
									continue
								}
							}
						}
					}
					blocks = append(blocks, pos)
				}
			}
		}
		b.mu.Lock()
		b.noteFloorBlocks = blocks
		b.noteFloorMap = nil
		b.noteFloorMultiMap = nil
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[NoteFloor] Registered %d note block(s).", len(blocks)))
	case "list":
		dir := "song"
		if len(args) >= 2 {
			dir = strings.Trim(strings.Join(args[1:], " "), "\"'")
			if dir == "" {
				dir = "song"
			}
		}
		files, err := b.listNoteFloorSongs(dir)
		if err != nil {
			b.reply("[NoteFloor] List failed: " + err.Error())
			return
		}
		if len(files) == 0 {
			b.reply(fmt.Sprintf("[NoteFloor] No .nbs or .json files found in %q.", dir))
			return
		}
		var items []string
		for i, f := range files {
			items = append(items, fmt.Sprintf("%d: %s", i+1, filepath.Base(f)))
		}
		b.reply(fmt.Sprintf("[NoteFloor] %s (%d): %s", dir, len(files), strings.Join(items, " | ")))
	case "ff", "fastforward", "fast-forward", "seek", "skip":
		if len(args) < 2 {
			b.reply("Usage: notefloor ff <seconds|duration> (e.g. 15 or 30s or -10s)")
			return
		}
		raw := strings.TrimSpace(args[1])
		var d time.Duration
		if parsed, err := time.ParseDuration(raw); err == nil {
			d = parsed
		} else if secs, err := strconv.ParseFloat(raw, 64); err == nil {
			d = time.Duration(secs * float64(time.Second))
		} else {
			b.reply("Usage: notefloor ff <seconds|duration> (e.g. 15 or 30s or -10s)")
			return
		}
		b.mu.Lock()
		ch := b.noteFloorSeekCh
		player := b.noteFloorPlayer
		active := b.noteFloorCancel != nil
		if active && player != nil {
			player.seek(d)
			b.mu.Unlock()
			b.reply(fmt.Sprintf("[NoteFloor] Seeked %v.", d))
			return
		}
		b.mu.Unlock()
		if !active || ch == nil {
			b.reply("[NoteFloor] Not playing.")
			return
		}
		select {
		case ch <- d:
			b.reply(fmt.Sprintf("[NoteFloor] Seeked %v.", d))
		default:
			b.reply("[NoteFloor] Seek busy, try again.")
		}
	case "analyse", "analyze":
		if len(args) < 2 {
			b.reply("Usage: notefloor analyse <path | dir num> [scan]")
			return
		}
		doScan := false
		pathArgs := args[1:]
		if len(pathArgs) >= 2 && strings.ToLower(strings.TrimSpace(pathArgs[len(pathArgs)-1])) == "scan" {
			doScan = true
			pathArgs = pathArgs[:len(pathArgs)-1]
		}
		songPath, _, resolved, err := b.resolveNoteFloorSongArgs(pathArgs)
		if err != nil {
			b.reply("[NoteFloor] " + err.Error())
			return
		}
		if !resolved {
			songPath = strings.Trim(strings.Join(pathArgs, " "), "\"'")
		}
		if songPath == "" {
			b.reply("Usage: notefloor analyse <path | dir num> [scan]")
			return
		}
		b.analyseNoteFloorSong(songPath, doScan)
	case "build", "create", "setup":
		if len(args) < 2 {
			b.reply("Usage: notefloor build <path | dir num | inst count>")
			return
		}
		songPath, rest, resolved, err := b.resolveNoteFloorSongArgs(args[1:])
		if err != nil {
			b.reply("[NoteFloor] " + err.Error())
			return
		}
		if resolved {
			b.startNoteFloorBuild(append([]string{songPath}, rest...))
			return
		}
		b.startNoteFloorBuild(args[1:])
	case "queue", "playlist", "q":
		b.noteFloorQueueCmd(args[1:])
	case "tune", "play":
		if len(args) < 2 {
			b.reply(fmt.Sprintf("Usage: notefloor %s <path | dir list | dir num> [mono|multiple] [unsafe] [tps] [loop]", sub))
			return
		}
		if len(args) >= 3 && strings.EqualFold(args[len(args)-1], "list") {
			dir := strings.Trim(strings.Join(args[1:len(args)-1], " "), "\"'")
			if dir == "" {
				dir = "song"
			}
			files, err := b.listNoteFloorSongs(dir)
			if err != nil {
				b.reply("[NoteFloor] List failed: " + err.Error())
				return
			}
			if len(files) == 0 {
				b.reply(fmt.Sprintf("[NoteFloor] No .nbs or .json files found in %q.", dir))
				return
			}
			var items []string
			for i, f := range files {
				items = append(items, fmt.Sprintf("%d: %s", i+1, filepath.Base(f)))
			}
			b.reply(fmt.Sprintf("[NoteFloor] %s (%d): %s", dir, len(files), strings.Join(items, " | ")))
			return
		}
		entry, loop, err := b.parseNoteFloorPlayArgs(args[1:])
		if err != nil {
			b.reply("[NoteFloor] " + err.Error())
			return
		}
		if entry.Path == "" {
			b.reply(fmt.Sprintf("Usage: notefloor %s <path | dir num> [mono|multiple] [unsafe] [tps] [loop]", sub))
			return
		}
		song, tickDur, err := loadNoteFloorSongWithSpeed(entry.Path, entry.SpeedTPS)
		if err != nil {
			b.reply("[NoteFloor] " + err.Error())
			return
		}
		b.runNoteFloorTask(sub == "play", func(ctx context.Context, seekCh <-chan time.Duration) {
			b.runSingleNoteFloorSong(ctx, seekCh, song, entry.Mode, entry.Unsafe, entry.Turbo, tickDur, loop, sub == "tune")
		})
	default:
		b.reply("Usage: notefloor <scan|set|mode|layout|list|analyse|build|tune|play|pause|resume|queue|ff|status|stop> ...")
	}
}

func (b *Bot) parseNoteFloorPlayArgs(args []string) (noteFloorQueueEntry, bool, error) {
	b.mu.Lock()
	mode := b.noteFloorMode
	cfg := b.cfg
	b.mu.Unlock()
	if mode == "" {
		mode = config.NoteFloorMode(cfg)
	}
	unsafe := false
	turbo := false
	loop := false
	var speedTPS float64
	resolvedPath, remainingArgs, resolved, err := b.resolveNoteFloorSongArgs(args)
	if err != nil {
		return noteFloorQueueEntry{}, false, err
	}
	var pathParts []string
	if resolved {
		pathParts = []string{resolvedPath}
	} else {
		remainingArgs = args
	}
	for _, a := range remainingArgs {
		al := strings.ToLower(strings.TrimSpace(a))
		switch al {
		case "mono":
			mode = "mono"
		case "multiple", "multi":
			mode = "multiple"
		case "unsafe", "fast", "true":
			unsafe = true
		case "unsafe2", "unsafe-unsafe", "turbo", "burst":
			unsafe = true
			turbo = true
		case "safe", "false":
			unsafe = false
			turbo = false
		case "loop", "repeat":
			loop = true
		default:
			if len(pathParts) > 0 {
				trimmed := strings.TrimSuffix(al, "tps")
				if v, err := strconv.ParseFloat(trimmed, 64); err == nil && v > 0 {
					speedTPS = v
					continue
				}
			}
			pathParts = append(pathParts, a)
		}
	}
	songPath := strings.Trim(strings.Join(pathParts, " "), "\"'")
	return noteFloorQueueEntry{
		Path:     songPath,
		Mode:     mode,
		Unsafe:   unsafe,
		Turbo:    turbo,
		SpeedTPS: speedTPS,
	}, loop, nil
}

func loadNoteFloorSongWithSpeed(songPath string, speedTPS float64) (notefloor.Song, time.Duration, error) {
	song, err := notefloor.LoadSong(songPath)
	if err != nil {
		return notefloor.Song{}, 0, fmt.Errorf("failed to load song: %w", err)
	}
	if len(song.Events) == 0 {
		return notefloor.Song{}, 0, fmt.Errorf("song has no note events")
	}
	tickDur := time.Duration(song.TickMs) * time.Millisecond
	if speedTPS > 0 {
		if speedTPS < 0.25 {
			speedTPS = 0.25
		}
		song.TempoTPS = speedTPS
		tickDur = time.Duration(math.Round(float64(time.Second) / speedTPS))
	}
	return song, tickDur, nil
}

func (b *Bot) runSingleNoteFloorSong(ctx context.Context, seekCh <-chan time.Duration, song notefloor.Song, mode string, unsafe, turbo bool, tickDur time.Duration, loop, tuneOnly bool) bool {
	if !tuneOnly {
		b.mu.Lock()
		isCreative := b.gameMode == 1 || b.gameMode == 4
		b.mu.Unlock()
		if isCreative {
			b.reply("[NoteFloor] Refusing to play in Creative mode (left-click destroys note blocks). Switch to Survival or use 'nf tune'.")
			return false
		}
	}
	var totalDur time.Duration
	if len(song.Events) > 0 {
		totalDur = time.Duration(song.Events[len(song.Events)-1].Tick) * tickDur
	}
	b.mu.Lock()
	b.noteFloorState = "tuning"
	b.noteFloorCurrentSong = song.Name
	b.noteFloorTotalDur = totalDur
	b.noteFloorStartedAt = time.Time{}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		if b.noteFloorCurrentSong == song.Name {
			b.noteFloorState = ""
			b.noteFloorStartedAt = time.Time{}
		}
		b.mu.Unlock()
	}()

	var pitchMap map[int]protocol.BlockPos
	var multiMap map[uint32]protocol.BlockPos
	var fireFn func(ev notefloor.Event, scratch []protocol.BlockPos) []protocol.BlockPos
	if mode == "multiple" {
		b.reply(fmt.Sprintf("[NoteFloor] Tuning %d note(s) [multiple] for %q...", len(song.UsedNotes), song.Name))
		var skipped []notefloor.Note
		var err error
		multiMap, skipped, err = b.tuneNoteFloorMultipleMode(ctx, song, unsafe, turbo)
		if err != nil {
			if ctx.Err() == nil {
				b.reply("[NoteFloor] Tune failed: " + err.Error())
			}
			return false
		}
		if len(skipped) > 0 {
			var skipStrs []string
			for i, s := range skipped {
				if i >= 8 {
					skipStrs = append(skipStrs, fmt.Sprintf("+%d more", len(skipped)-i))
					break
				}
				skipStrs = append(skipStrs, fmt.Sprintf("%s(%d):n%d", notefloor.InstrumentName(s.Inst), s.Inst, s.Pitch))
			}
			b.reply(fmt.Sprintf("[NoteFloor] Tuned %d/%d [multiple]; skipped %d missing block(s): %s",
				len(multiMap), len(song.UsedNotes), len(skipped), strings.Join(skipStrs, ", ")))
		} else {
			b.reply(fmt.Sprintf("[NoteFloor] Tuned %d/%d [multiple] for %q.", len(multiMap), len(song.UsedNotes), song.Name))
		}
		fireFn = func(ev notefloor.Event, scratch []protocol.BlockPos) []protocol.BlockPos {
			scratch = scratch[:0]
			for _, n := range ev.Notes {
				if pos, ok := multiMap[notefloor.NoteKey(n.Inst, n.Pitch)]; ok {
					scratch = append(scratch, pos)
				}
			}
			b.queueNoteBlockLeftClicks(scratch)
			return scratch
		}
	} else {
		b.reply(fmt.Sprintf("[NoteFloor] Tuning %d unique pitch(es) [mono] for %q...", len(song.UsedPitches), song.Name))
		var skipped []int
		var err error
		pitchMap, skipped, err = b.tuneNoteFloorMonoMode(ctx, song, unsafe, turbo)
		if err != nil {
			if ctx.Err() == nil {
				b.reply("[NoteFloor] Tune failed: " + err.Error())
			}
			return false
		}
		if len(skipped) > 0 {
			b.reply(fmt.Sprintf("[NoteFloor] Tuned %d/%d [mono]; skipped %d pitch(es) (not enough blocks).",
				len(pitchMap), len(song.UsedPitches), len(skipped)))
		} else if tuneOnly {
			b.reply(fmt.Sprintf("[NoteFloor] Tuned %d pitch(es) [mono] for %q.", len(pitchMap), song.Name))
		}
		fireFn = func(ev notefloor.Event, scratch []protocol.BlockPos) []protocol.BlockPos {
			scratch = scratch[:0]
			for _, p := range ev.Pitches {
				if pos, ok := pitchMap[p]; ok {
					scratch = append(scratch, pos)
				}
			}
			b.queueNoteBlockLeftClicks(scratch)
			return scratch
		}
	}
	b.mu.Lock()
	b.noteFloorTunedSong = song.Name
	b.mu.Unlock()
	if tuneOnly {
		return true
	}

	b.mu.Lock()
	syncTick := config.NoteFloorSyncTickOn(b.cfg)
	b.noteFloorState = "playing"
	b.noteFloorStartedAt = time.Now()
	b.mu.Unlock()

	loopNote := ""
	if loop {
		loopNote = ", loop"
	}
	if syncTick {
		b.reply(fmt.Sprintf("[NoteFloor] Playing %q [%s, sync-tick] (%d events, %.2f TPS%s)...", song.Name, mode, len(song.Events), song.TempoTPS, loopNote))
		player := &noteFloorTickPlayer{
			song:     song,
			mode:     mode,
			loop:     loop,
			tickDur:  tickDur,
			pitchMap: pitchMap,
			multiMap: multiMap,
			done:     make(chan struct{}),
		}
		b.mu.Lock()
		if ctx.Err() != nil {
			b.mu.Unlock()
			return false
		}
		b.noteFloorPlayer = player
		b.mu.Unlock()

		select {
		case <-ctx.Done():
			b.mu.Lock()
			if b.noteFloorPlayer == player {
				b.noteFloorPlayer = nil
			}
			b.mu.Unlock()
			player.closeDone()
			return false
		case <-player.done:
		}
		if ctx.Err() == nil {
			b.reply(fmt.Sprintf("[NoteFloor] Finished playing %q.", song.Name))
			return true
		}
		return false
	}

	b.reply(fmt.Sprintf("[NoteFloor] Playing %q [%s] (%d events, %.2f TPS%s)...", song.Name, mode, len(song.Events), song.TempoTPS, loopNote))
	b.mu.Lock()
	pauseCh := b.noteFloorPauseCh
	b.mu.Unlock()
	var scratch []protocol.BlockPos
	notefloor.PlayEventsWithPause(ctx, seekCh, pauseCh, song, tickDur, loop, func(ev notefloor.Event) {
		scratch = fireFn(ev, scratch)
	})
	if ctx.Err() == nil {
		b.reply(fmt.Sprintf("[NoteFloor] Finished playing %q.", song.Name))
		return true
	}
	return false
}

func (b *Bot) startNoteFloorQueue() {
	b.mu.Lock()
	hasItems := len(b.noteFloorQueue) > 0
	b.mu.Unlock()
	if !hasItems {
		b.reply("[NoteFloor] Queue is empty.")
		return
	}
	b.runNoteFloorTask(true, func(ctx context.Context, seekCh <-chan time.Duration) {
		for ctx.Err() == nil {
			b.mu.Lock()
			if len(b.noteFloorQueue) == 0 {
				b.mu.Unlock()
				b.reply("[NoteFloor] Queue finished.")
				return
			}
			entry := b.noteFloorQueue[0]
			b.noteFloorQueue = b.noteFloorQueue[1:]
			remaining := len(b.noteFloorQueue)
			b.mu.Unlock()

			song, tickDur, err := loadNoteFloorSongWithSpeed(entry.Path, entry.SpeedTPS)
			if err != nil {
				b.reply(fmt.Sprintf("[NoteFloor] Skipping %q: %v", filepath.Base(entry.Path), err))
				continue
			}
			if remaining > 0 {
				b.reply(fmt.Sprintf("[NoteFloor] Queue: now playing %q (%d more queued).", song.Name, remaining))
			}
			b.runSingleNoteFloorSong(ctx, seekCh, song, entry.Mode, entry.Unsafe, entry.Turbo, tickDur, false, false)
		}
	})
}

func (b *Bot) noteFloorQueueCmd(args []string) {
	sub := "list"
	if len(args) > 0 {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
	}
	switch sub {
	case "list", "show", "status":
		b.mu.Lock()
		q := append([]noteFloorQueueEntry(nil), b.noteFloorQueue...)
		b.mu.Unlock()
		if len(q) == 0 {
			b.reply("[NoteFloor] Queue is empty.")
			return
		}
		parts := make([]string, len(q))
		for i, e := range q {
			extra := e.Mode
			if e.SpeedTPS > 0 {
				extra += fmt.Sprintf(", %.2f TPS", e.SpeedTPS)
			}
			if e.Unsafe {
				extra += ", unsafe"
			}
			parts[i] = fmt.Sprintf("%d: %s [%s]", i+1, filepath.Base(e.Path), extra)
		}
		b.reply(fmt.Sprintf("[NoteFloor] Queue (%d): %s", len(q), strings.Join(parts, " | ")))
	case "add", "push", "enqueue":
		if len(args) < 2 {
			b.reply("Usage: notefloor queue add <path | dir num> [mono|multiple] [unsafe] [tps]")
			return
		}
		entry, _, err := b.parseNoteFloorPlayArgs(args[1:])
		if err != nil {
			b.reply("[NoteFloor] " + err.Error())
			return
		}
		if entry.Path == "" {
			b.reply("Usage: notefloor queue add <path | dir num> [mono|multiple] [unsafe] [tps]")
			return
		}
		if _, _, err := loadNoteFloorSongWithSpeed(entry.Path, entry.SpeedTPS); err != nil {
			b.reply("[NoteFloor] " + err.Error())
			return
		}
		b.mu.Lock()
		b.noteFloorQueue = append(b.noteFloorQueue, entry)
		pos := len(b.noteFloorQueue)
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[NoteFloor] Queued #%d: %s [%s].", pos, filepath.Base(entry.Path), entry.Mode))
	case "remove", "rm", "del", "delete":
		if len(args) < 2 {
			b.reply("Usage: notefloor queue remove <number>")
			return
		}
		idx, err := strconv.Atoi(strings.TrimSpace(args[1]))
		if err != nil || idx < 1 {
			b.reply("Usage: notefloor queue remove <number>")
			return
		}
		b.mu.Lock()
		if idx > len(b.noteFloorQueue) {
			n := len(b.noteFloorQueue)
			b.mu.Unlock()
			b.reply(fmt.Sprintf("[NoteFloor] Queue index %d out of range (1..%d).", idx, n))
			return
		}
		removed := b.noteFloorQueue[idx-1]
		b.noteFloorQueue = append(b.noteFloorQueue[:idx-1], b.noteFloorQueue[idx:]...)
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[NoteFloor] Removed #%d: %s.", idx, filepath.Base(removed.Path)))
	case "clear", "empty":
		b.mu.Lock()
		n := len(b.noteFloorQueue)
		b.noteFloorQueue = nil
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[NoteFloor] Cleared %d song(s) from queue.", n))
	case "play", "start", "run", "next", "skip":
		b.startNoteFloorQueue()
	default:
		b.reply("Usage: notefloor queue <add|list|play|next|remove|clear>")
	}
}
