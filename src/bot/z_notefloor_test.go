package bot

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"
	"time"

	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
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

func TestQueueNoteBlockLeftClicksBatch(t *testing.T) {
	var b Bot
	b.conn = &minecraft.Conn{} // non-nil sentinel; no packets written in queueNoteBlockLeftClicks
	positions := []protocol.BlockPos{
		{1, 64, 2},
		{3, 64, 4},
		{5, 64, 6},
	}
	if !b.queueNoteBlockLeftClicks(positions) {
		t.Fatalf("expected queueNoteBlockLeftClicks to succeed")
	}
	if len(b.noteLeftQueue) != len(positions) {
		t.Fatalf("expected %d queued clicks, got %d", len(positions), len(b.noteLeftQueue))
	}
	for i, want := range positions {
		if b.noteLeftQueue[i] != want {
			t.Fatalf("slot %d: expected %v, got %v", i, want, b.noteLeftQueue[i])
		}
	}
}

func TestTuneNoteFloorReusesKnownPitches(t *testing.T) {
	p1 := protocol.BlockPos{10, 64, 10}
	p2 := protocol.BlockPos{11, 64, 10}
	b := &Bot{
		noteFloorBlocks: []protocol.BlockPos{p1, p2},
		noteBlockPitches: map[protocol.BlockPos]int{
			p1: 7,
			p2: 12,
		},
	}
	song := noteFloorSong{
		UsedPitches: []int{12, 7},
		UsedNotes: []noteFloorNote{
			{Inst: 0, Pitch: 12},
			{Inst: 0, Pitch: 7},
		},
	}

	monoMap, skippedMono, err := b.tuneNoteFloorMono(context.Background(), song, false)
	if err != nil {
		t.Fatalf("tuneNoteFloorMono error: %v", err)
	}
	if len(skippedMono) != 0 || monoMap[7] != p1 || monoMap[12] != p2 {
		t.Fatalf("unexpected mono result: map=%v skipped=%v", monoMap, skippedMono)
	}

	multiMap, skippedMulti, err := b.tuneNoteFloorMultiple(context.Background(), song, false)
	if err != nil {
		t.Fatalf("tuneNoteFloorMultiple error: %v", err)
	}
	if len(skippedMulti) != 0 || multiMap[noteKey(0, 7)] != p1 || multiMap[noteKey(0, 12)] != p2 {
		t.Fatalf("unexpected multi result: map=%v skipped=%v", multiMap, skippedMulti)
	}
}

func TestPlayNoteFloorEventsFastForwardAndCancel(t *testing.T) {
	song := noteFloorSong{
		Events: []noteFloorEvent{
			{Tick: 0, Pitches: []int{1}},
			{Tick: 10, Pitches: []int{2}},
			{Tick: 20, Pitches: []int{3}},
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	seekCh := make(chan time.Duration, 1)

	var played []int
	playNoteFloorEvents(ctx, seekCh, song, 20*time.Millisecond, false, func(ev noteFloorEvent) {
		played = append(played, ev.Pitches[0])
		if ev.Tick == 0 {
			seekCh <- 250 * time.Millisecond // jump past Tick 10 (200ms)
		}
	})
	if len(played) != 2 || played[0] != 1 || played[1] != 3 {
		t.Fatalf("expected [1 3] after fast-forward, got %v", played)
	}
}

func TestRunNoteFloorTaskGenerationSafety(t *testing.T) {
	var b Bot
	started1 := make(chan struct{})
	b.runNoteFloorTask(false, func(ctx context.Context, _ <-chan time.Duration) {
		close(started1)
		<-ctx.Done()
		time.Sleep(30 * time.Millisecond) // simulate slow exit
	})
	<-started1

	b.runNoteFloorTask(false, func(ctx context.Context, _ <-chan time.Duration) {
		<-ctx.Done()
	})

	time.Sleep(60 * time.Millisecond)
	b.mu.Lock()
	active := b.noteFloorCancel != nil
	b.mu.Unlock()
	if !active {
		t.Fatalf("expected second task's noteFloorCancel to remain active after first task exited")
	}
	if !b.stopNoteFloor() {
		t.Fatalf("expected stopNoteFloor to stop the active second task")
	}
}
