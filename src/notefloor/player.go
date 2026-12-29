package notefloor

import (
	"context"
	"time"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// PlanMonoReuse matches required pitches against existing mappings and any other
// unused blocks that already have the target pitch in knownPitches.
func PlanMonoReuse(
	usedPitches []int,
	blocks []protocol.BlockPos,
	existing map[int]protocol.BlockPos,
	knownPitches map[protocol.BlockPos]int,
) (map[int]protocol.BlockPos, map[protocol.BlockPos]bool, []int) {
	usedBlocks := make(map[protocol.BlockPos]bool)
	result := make(map[int]protocol.BlockPos)
	var needAssign []int
	for _, p := range usedPitches {
		if pos, ok := existing[p]; ok {
			if cur, known := knownPitches[pos]; known && cur == p {
				result[p] = pos
				usedBlocks[pos] = true
				continue
			}
		}
		needAssign = append(needAssign, p)
	}

	pitchPool := make(map[int][]protocol.BlockPos)
	for _, pos := range blocks {
		if usedBlocks[pos] {
			continue
		}
		if cur, known := knownPitches[pos]; known {
			pitchPool[cur] = append(pitchPool[cur], pos)
		}
	}

	var stillNeed []int
	for _, p := range needAssign {
		matched := false
		for _, pos := range pitchPool[p] {
			if !usedBlocks[pos] {
				result[p] = pos
				usedBlocks[pos] = true
				matched = true
				break
			}
		}
		if !matched {
			stillNeed = append(stillNeed, p)
		}
	}
	return result, usedBlocks, stillNeed
}

// PlanMultipleReuse matches required (inst, pitch) notes against existing mappings
// and any other unused blocks that already have the matching instrument and pitch.
func PlanMultipleReuse(
	usedNotes []Note,
	blocks []protocol.BlockPos,
	blockInst map[protocol.BlockPos]int,
	existing map[uint32]protocol.BlockPos,
	knownPitches map[protocol.BlockPos]int,
) (map[uint32]protocol.BlockPos, map[protocol.BlockPos]bool, []Note) {
	usedBlocks := make(map[protocol.BlockPos]bool)
	result := make(map[uint32]protocol.BlockPos)
	var needAssign []Note

	for _, n := range usedNotes {
		k := NoteKey(n.Inst, n.Pitch)
		if pos, ok := existing[k]; ok {
			if bInst, has := blockInst[pos]; has && bInst == n.Inst {
				if cur, known := knownPitches[pos]; known && cur == n.Pitch {
					result[k] = pos
					usedBlocks[pos] = true
					continue
				}
			}
		}
		needAssign = append(needAssign, n)
	}

	instPitchPool := make(map[uint32][]protocol.BlockPos)
	for _, pos := range blocks {
		if usedBlocks[pos] {
			continue
		}
		if cur, known := knownPitches[pos]; known {
			k := NoteKey(blockInst[pos], cur)
			instPitchPool[k] = append(instPitchPool[k], pos)
		}
	}

	var stillNeed []Note
	for _, n := range needAssign {
		k := NoteKey(n.Inst, n.Pitch)
		matched := false
		for _, pos := range instPitchPool[k] {
			if !usedBlocks[pos] {
				result[k] = pos
				usedBlocks[pos] = true
				matched = true
				break
			}
		}
		if !matched {
			stillNeed = append(stillNeed, n)
		}
	}
	return result, usedBlocks, stillNeed
}

// ResetReusableTimer safely stops, drains, and resets a reusable time.Timer.
func ResetReusableTimer(t *time.Timer, d time.Duration) {
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
	t.Reset(d)
}

// PlayEvents drives timed playback of song events, supporting seek/fast-forward
// deltas via seekCh, optional looping, and cancellation via ctx.
func PlayEvents(ctx context.Context, seekCh <-chan time.Duration, song Song, tickDur time.Duration, loop bool, fireFn func(ev Event)) {
	PlayEventsWithPause(ctx, seekCh, nil, song, tickDur, loop, fireFn)
}

// PlayEventsWithPause drives timed playback of song events with pause/resume
// support via pauseCh (true pauses, false resumes).
func PlayEventsWithPause(ctx context.Context, seekCh <-chan time.Duration, pauseCh <-chan bool, song Song, tickDur time.Duration, loop bool, fireFn func(ev Event)) {
	timer := time.NewTimer(0)
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	defer timer.Stop()

	applySeek := func(startTime time.Time, delta time.Duration, now time.Time, i int) (time.Time, int) {
		startTime = startTime.Add(-delta)
		if delta < 0 {
			j := 0
			for j < len(song.Events) && startTime.Add(time.Duration(song.Events[j].Tick)*tickDur).Before(now) {
				j++
			}
			return startTime, j
		}
		for i < len(song.Events) && !startTime.Add(time.Duration(song.Events[i].Tick)*tickDur).After(now) {
			i++
		}
		return startTime, i
	}

	waitPaused := func(startTime time.Time, i int) (time.Time, int, bool) {
		pausedAt := time.Now()
		for {
			select {
			case <-ctx.Done():
				return startTime, i, false
			case p := <-pauseCh:
				if !p {
					return startTime.Add(time.Since(pausedAt)), i, true
				}
			case delta := <-seekCh:
				startTime, i = applySeek(startTime, delta, pausedAt, i)
			}
		}
	}

	for {
		startTime := time.Now()
		i := 0
		for i < len(song.Events) {
			if ctx.Err() != nil {
				return
			}
			ev := song.Events[i]
			targetTime := startTime.Add(time.Duration(ev.Tick) * tickDur)
			if wait := time.Until(targetTime); wait > 0 {
				ResetReusableTimer(timer, wait)
				select {
				case <-ctx.Done():
					return
				case p := <-pauseCh:
					if p {
						var ok bool
						startTime, i, ok = waitPaused(startTime, i)
						if !ok {
							return
						}
						continue
					}
				case delta := <-seekCh:
					startTime, i = applySeek(startTime, delta, time.Now(), i)
					continue
				case <-timer.C:
				}
			}
			select {
			case p := <-pauseCh:
				if p {
					var ok bool
					startTime, i, ok = waitPaused(startTime, i)
					if !ok {
						return
					}
					continue
				}
			case delta := <-seekCh:
				startTime, i = applySeek(startTime, delta, time.Now(), i)
				continue
			default:
			}
			fireFn(ev)
			i++
		}
		if !loop {
			return
		}
		gap := tickDur
		if gap < 100*time.Millisecond {
			gap = 100 * time.Millisecond
		}
		ResetReusableTimer(timer, gap)
		select {
		case <-ctx.Done():
			return
		case p := <-pauseCh:
			if p {
				var ok bool
				startTime, i, ok = waitPaused(startTime, i)
				if !ok {
					return
				}
			}
		case <-timer.C:
		}
	}
}
