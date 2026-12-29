package bot

import (
	"context"
	"fmt"
	"time"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

type noteFloorTuneJob struct {
	pos         protocol.BlockPos
	targetPitch int
}

// tuneNoteBlocksTurbo tunes all jobs concurrently ("unsafe-unsafe" / burst mode):
//  1. Batch-probes any blocks with unknown pitch in one flushed pass.
//  2. Sends all required right-clicks for every mismatched block together.
//  3. Waits once for server confirmations instead of waiting per block.
func (b *Bot) tuneNoteBlocksTurbo(ctx context.Context, jobs []noteFloorTuneJob) error {
	if len(jobs) == 0 {
		return nil
	}
	b.mu.Lock()
	c := b.conn
	b.mu.Unlock()
	if c == nil {
		return fmt.Errorf("not connected")
	}

	// Pass 1: batch-probe unknown pitches.
	var unknown []protocol.BlockPos
	for _, j := range jobs {
		if _, ok := b.readNoteBlockPitch(j.pos); !ok {
			unknown = append(unknown, j.pos)
		}
	}
	if len(unknown) > 0 {
		for i, pos := range unknown {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			b.sendNoteBlockClick(pos, false)
			if (i+1)%48 == 0 {
				_ = c.Flush()
			}
		}
		_ = c.Flush()

		deadline := time.Now().Add(500 * time.Millisecond)
		for time.Now().Before(deadline) {
			remaining := 0
			for _, pos := range unknown {
				if _, ok := b.readNoteBlockPitch(pos); !ok {
					remaining++
				}
			}
			if remaining == 0 {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
	}

	// Pass 2: blast all tuning clicks across every mismatched block at once.
	sent := 0
	for _, j := range jobs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		cur, ok := b.readNoteBlockPitch(j.pos)
		if !ok || cur == j.targetPitch {
			continue
		}
		needed := (j.targetPitch - cur + 25) % 25
		for k := 0; k < needed; k++ {
			b.sendNoteBlockClick(j.pos, false)
			sent++
			if sent%48 == 0 {
				_ = c.Flush()
			}
		}
	}
	if sent == 0 {
		return nil
	}
	_ = c.Flush()

	// Pass 3: wait once for server pitch updates to settle.
	deadline := time.Now().Add(600 * time.Millisecond)
	for time.Now().Before(deadline) {
		remaining := 0
		for _, j := range jobs {
			if cur, ok := b.readNoteBlockPitch(j.pos); !ok || cur != j.targetPitch {
				remaining++
			}
		}
		if remaining == 0 {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	return nil
}
