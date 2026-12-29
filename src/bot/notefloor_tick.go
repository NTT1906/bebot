package bot

import (
	"sync"
	"time"

	"bebot/src/notefloor"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

type noteFloorTickPlayer struct {
	song     notefloor.Song
	mode     string
	loop     bool
	tickDur  time.Duration
	elapsed  time.Duration
	started  bool
	eventIdx int
	paused   bool
	pitchMap map[int]protocol.BlockPos
	multiMap map[uint32]protocol.BlockPos
	done     chan struct{}
	once     sync.Once
}

func (p *noteFloorTickPlayer) closeDone() {
	p.once.Do(func() {
		if p.done != nil {
			close(p.done)
		}
	})
}

func (p *noteFloorTickPlayer) seek(delta time.Duration) {
	p.elapsed += delta
	if p.elapsed < 0 {
		p.elapsed = 0
	}
	if delta < 0 {
		j := 0
		for j < len(p.song.Events) && time.Duration(p.song.Events[j].Tick)*p.tickDur < p.elapsed {
			j++
		}
		p.eventIdx = j
		return
	}
	for p.eventIdx < len(p.song.Events) && time.Duration(p.song.Events[p.eventIdx].Tick)*p.tickDur < p.elapsed {
		p.eventIdx++
	}
}

// tickNoteFloorPlayer advances tick-synced NoteFloor playback by exactly one
// 50ms Minecraft server tick, appending due note clicks directly into noteLeftQueue.
func (b *Bot) tickNoteFloorPlayer() {
	b.mu.Lock()
	p := b.noteFloorPlayer
	if p == nil {
		b.mu.Unlock()
		return
	}
	if b.gameMode == 1 || b.gameMode == 4 {
		b.noteFloorPlayer = nil
		b.noteLeftQueue = nil
		b.mu.Unlock()
		p.closeDone()
		b.reply("[NoteFloor] Stopped playback: switched to Creative mode (left-click destroys note blocks).")
		return
	}
	if p.paused {
		b.mu.Unlock()
		return
	}
	if !p.started {
		p.started = true
		p.elapsed = 0
	} else {
		p.elapsed += 50 * time.Millisecond
	}

	var fired []protocol.BlockPos
	for p.eventIdx < len(p.song.Events) {
		ev := p.song.Events[p.eventIdx]
		if time.Duration(ev.Tick)*p.tickDur > p.elapsed {
			break
		}
		if p.mode == "multiple" {
			for _, n := range ev.Notes {
				if pos, ok := p.multiMap[notefloor.NoteKey(n.Inst, n.Pitch)]; ok {
					fired = append(fired, pos)
				}
			}
		} else {
			for _, pitch := range ev.Pitches {
				if pos, ok := p.pitchMap[pitch]; ok {
					fired = append(fired, pos)
				}
			}
		}
		p.eventIdx++
	}

	if len(fired) > 0 && b.conn != nil {
		b.setFacingLookLocked(fired[len(fired)-1])
		b.noteLeftQueue = append(b.noteLeftQueue, fired...)
	}

	if p.eventIdx >= len(p.song.Events) {
		if p.loop {
			gap := p.tickDur
			if gap < 100*time.Millisecond {
				gap = 100 * time.Millisecond
			}
			p.elapsed = -gap
			p.eventIdx = 0
		} else {
			b.noteFloorPlayer = nil
			b.mu.Unlock()
			p.closeDone()
			return
		}
	}
	b.mu.Unlock()
}
