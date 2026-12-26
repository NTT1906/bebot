package bot

import (
	"bytes"
	"encoding/binary"
	"testing"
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

	// NBS v5 header
	wI16(0)    // version marker
	wU8(5)     // version 5
	wU8(16)    // vanilla instrument count
	wU16(2)    // song length
	wU16(3)    // 3 layers
	wStr("test")
	wStr("author")
	wStr("")
	wStr("")
	wU16(1000) // 10.00 TPS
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

	// Tick 0:
	// - Layer 0: inst=0, key=45 (pitch=12), vel=100 (KEPT)
	// - Layer 1: inst=1, key=46 (pitch=13), vel=100 (SKIPPED: layer locked=1)
	// - Layer 2: inst=2, key=47 (pitch=14), vel=100 (SKIPPED: layer vol=0)
	wU16(1) // tickJump = 1 -> tick 0
	wU16(1) // layerJump = 1 -> layer 0
	wU8(0)
	wU8(45)
	wU8(100)
	wU8(100)
	wI16(0)
	wU16(1) // layerJump = 1 -> layer 1
	wU8(1)
	wU8(46)
	wU8(100)
	wU8(100)
	wI16(0)
	wU16(1) // layerJump = 1 -> layer 2
	wU8(2)
	wU8(47)
	wU8(100)
	wU8(100)
	wI16(0)
	wU16(0) // end tick 0

	// Tick 1:
	// - Layer 0: inst=0, key=48 (pitch=15), vel=0 (SKIPPED: velocity==0)
	wU16(1) // tickJump = 1 -> tick 1
	wU16(1) // layerJump = 1 -> layer 0
	wU8(0)
	wU8(48)
	wU8(0) // velocity == 0
	wU8(100)
	wI16(0)
	wU16(0) // end tick 1

	wU16(0) // end notes

	// Layers:
	// Layer 0: unlocked, vol 100
	wStr("L0")
	wU8(0)
	wU8(100)
	wU8(100)
	// Layer 1: locked (muted), vol 100
	wStr("L1")
	wU8(1)
	wU8(100)
	wU8(100)
	// Layer 2: unlocked, vol 0
	wStr("L2")
	wU8(0)
	wU8(0)
	wU8(100)

	song, err := parseNBSSong(buf.Bytes(), "test.nbs")
	if err != nil {
		t.Fatalf("parseNBSSong error: %v", err)
	}
	if len(song.Events) != 1 {
		t.Fatalf("expected 1 event, got %d: %+v", len(song.Events), song.Events)
	}
	if len(song.Events[0].Notes) != 1 {
		t.Fatalf("expected 1 note in tick 0, got %+v", song.Events[0].Notes)
	}
	got := song.Events[0].Notes[0]
	if got.Inst != 0 || got.Pitch != 12 {
		t.Fatalf("expected Inst=0 Pitch=12, got %+v", got)
	}
}
