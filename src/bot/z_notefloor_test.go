package bot

import (
	"context"
	"testing"
	"time"

	"bebot/src/notefloor"

	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

func TestQueueNoteBlockLeftClicksBatch(t *testing.T) {
	var b Bot
	b.conn = &minecraft.Conn{}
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
	song := notefloor.Song{
		UsedPitches: []int{12, 7},
		UsedNotes: []notefloor.Note{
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
	if len(skippedMulti) != 0 || multiMap[notefloor.NoteKey(0, 7)] != p1 || multiMap[notefloor.NoteKey(0, 12)] != p2 {
		t.Fatalf("unexpected multi result: map=%v skipped=%v", multiMap, skippedMulti)
	}
}

func TestRunNoteFloorTaskGenerationSafety(t *testing.T) {
	var b Bot
	started1 := make(chan struct{})
	b.runNoteFloorTask(false, func(ctx context.Context, _ <-chan time.Duration) {
		close(started1)
		<-ctx.Done()
		time.Sleep(30 * time.Millisecond)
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
