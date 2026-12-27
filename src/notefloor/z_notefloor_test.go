package notefloor

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"
	"time"
)

func TestParseNBSSongSkipsSilentAndMutedNotes(t *testing.T) {
	var buf bytes.Buffer
	wU8 := func(v uint8) { _ = binary.Write(&buf, binary.LittleEndian, v) }
	wI16 := func(v int16) { _ = binary.Write(&buf, binary.LittleEndian, v) }
	wU16 := func(v uint16) { _ = binary.Write(&buf, binary.LittleEndian, v) }
	wI32 := func(v int32) { _ = binary.Write(&buf, binary.LittleEndian, v) }
	wStr := func(s string) {
		wI32(int32(len(s)))
		buf.WriteString(s)
	}

	wI16(0)
	wU8(5)
	wU8(16)
	wU16(2)
	wU16(3)
	wStr("test")
	wStr("author")
	wStr("")
	wStr("")
	wU16(1000)
	wU8(0)
	wU8(0)
	wU8(4)
	for i := 0; i < 5; i++ {
		wI32(0)
	}
	wStr("")
	wU8(0)
	wU8(0)
	wU16(0)

	// Tick 0: Layer 0 kept, Layer 1 muted (lock=1), Layer 2 vol=0
	wU16(1)
	wU16(1)
	wU8(0)
	wU8(45)
	wU8(100)
	wU8(100)
	wI16(0)
	wU16(1)
	wU8(1)
	wU8(46)
	wU8(100)
	wU8(100)
	wI16(0)
	wU16(1)
	wU8(2)
	wU8(47)
	wU8(100)
	wU8(100)
	wI16(0)
	wU16(0)

	// Tick 1: velocity == 0
	wU16(1)
	wU16(1)
	wU8(0)
	wU8(48)
	wU8(0)
	wU8(100)
	wI16(0)
	wU16(0)

	wU16(0)

	wStr("L0")
	wU8(0)
	wU8(100)
	wU8(100)
	wStr("L1")
	wU8(1)
	wU8(100)
	wU8(100)
	wStr("L2")
	wU8(0)
	wU8(0)
	wU8(100)

	song, err := ParseNBSSong(buf.Bytes(), "test.nbs")
	if err != nil {
		t.Fatalf("ParseNBSSong error: %v", err)
	}
	if len(song.Events) != 1 || len(song.Events[0].Notes) != 1 {
		t.Fatalf("expected 1 event with 1 note, got %+v", song.Events)
	}
	got := song.Events[0].Notes[0]
	if got.Inst != 0 || got.Pitch != 12 {
		t.Fatalf("expected Inst=0 Pitch=12, got %+v", got)
	}
}

func TestPlayEventsFastForwardAndCancel(t *testing.T) {
	song := Song{
		Events: []Event{
			{Tick: 0, Pitches: []int{1}},
			{Tick: 10, Pitches: []int{2}},
			{Tick: 20, Pitches: []int{3}},
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	seekCh := make(chan time.Duration, 1)

	var played []int
	PlayEvents(ctx, seekCh, song, 20*time.Millisecond, false, func(ev Event) {
		played = append(played, ev.Pitches[0])
		if ev.Tick == 0 {
			seekCh <- 250 * time.Millisecond
		}
	})
	if len(played) != 2 || played[0] != 1 || played[1] != 3 {
		t.Fatalf("expected [1 3] after fast-forward, got %v", played)
	}
}
