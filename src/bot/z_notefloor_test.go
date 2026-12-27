package bot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bebot/src/notefloor"

	"github.com/go-gl/mathgl/mgl32"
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

func TestNoteFloorQueueCommands(t *testing.T) {
	tmp := t.TempDir()
	songPath := filepath.Join(tmp, "demo.json")
	if err := os.WriteFile(songPath, []byte(`{"name":"Demo","tempo_tps":10,"tick_ms":100,"events":[{"tick":0,"pitches":[6]}]}`), 0o600); err != nil {
		t.Fatalf("write song: %v", err)
	}
	var replies []string
	b := &Bot{
		fromConsole:   true,
		testReplyHook: func(msg string) { replies = append(replies, msg) },
	}

	b.noteFloorCmd([]string{"queue", "add", songPath, "multiple", "unsafe", "12"})
	b.noteFloorCmd([]string{"queue", "add", songPath, "mono"})
	if len(b.noteFloorQueue) != 2 {
		t.Fatalf("expected 2 queued songs, got %d (%v)", len(b.noteFloorQueue), replies)
	}
	if b.noteFloorQueue[0].Mode != "multiple" || !b.noteFloorQueue[0].Unsafe || b.noteFloorQueue[0].SpeedTPS != 12 {
		t.Fatalf("unexpected first queue entry: %+v", b.noteFloorQueue[0])
	}

	b.noteFloorCmd([]string{"queue", "list"})
	if len(replies) == 0 || !strings.Contains(replies[len(replies)-1], "Queue (2)") {
		t.Fatalf("expected queue list reply, got %v", replies)
	}

	b.noteFloorCmd([]string{"queue", "remove", "1"})
	if len(b.noteFloorQueue) != 1 || b.noteFloorQueue[0].Mode != "mono" {
		t.Fatalf("expected mono song remaining after remove, got %+v", b.noteFloorQueue)
	}

	b.noteFloorCmd([]string{"queue", "clear"})
	if len(b.noteFloorQueue) != 0 {
		t.Fatalf("expected empty queue after clear, got %d", len(b.noteFloorQueue))
	}
}

func TestPickStandTargetNearAndNoMoveWhenInReach(t *testing.T) {
	origin := mgl32.Vec3{0, 65.62, 0}
	near := protocol.BlockPos{2, 64, 0}
	b := &Bot{pos: origin}
	moved, ok := b.ensureReachableForNoteBlock(context.Background(), near, origin)
	if moved || !ok {
		t.Fatalf("expected no movement when already in reach, got moved=%v ok=%v", moved, ok)
	}

	far := protocol.BlockPos{10, 64, 0}
	target := pickStandTargetNear(origin, far, 5.5)
	eyeAtTarget := mgl32.Vec3{float32(target.X()) + 0.5, float32(target.Y()) + 1.62, float32(target.Z()) + 0.5}
	if !isPosWithinReach(eyeAtTarget, far, 5.5) {
		t.Fatalf("expected stand target %v to place %v within reach", target, far)
	}
	if target.X() <= 0 || target.X() >= 10 {
		t.Fatalf("expected stand target between origin and far block, got %v", target)
	}
}

func TestNormalizeNoteFloorTrailingAction(t *testing.T) {
	cases := []struct {
		in   []string
		want []string
	}{
		{[]string{"play", "song/a.nbs", "loop"}, []string{"play", "song/a.nbs", "loop"}},
		{[]string{"song/a.nbs", "play", "loop"}, []string{"play", "song/a.nbs", "loop"}},
		{[]string{"song", "3", "build"}, []string{"build", "song", "3"}},
		{[]string{"song/a.nbs", "analyse", "scan"}, []string{"analyse", "song/a.nbs", "scan"}},
	}
	for _, tc := range cases {
		got := normalizeNoteFloorTrailingAction(tc.in)
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Fatalf("normalizeNoteFloorTrailingAction(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestNoteFloorTickPlayerSync(t *testing.T) {
	p0 := protocol.BlockPos{1, 68, 1}
	p1 := protocol.BlockPos{2, 68, 1}
	p2 := protocol.BlockPos{3, 68, 1}
	player := &noteFloorTickPlayer{
		song: notefloor.Song{
			Events: []notefloor.Event{
				{Tick: 0, Pitches: []int{0}},
				{Tick: 1, Pitches: []int{1}},
				{Tick: 2, Pitches: []int{2}},
			},
		},
		mode:    "mono",
		tickDur: 50 * time.Millisecond, // exact 20 TPS
		pitchMap: map[int]protocol.BlockPos{
			0: p0,
			1: p1,
			2: p2,
		},
		done: make(chan struct{}),
	}
	b := &Bot{
		conn:            &minecraft.Conn{},
		noteFloorPlayer: player,
	}

	want := []protocol.BlockPos{p0, p1, p2}
	for i, exp := range want {
		b.noteLeftQueue = nil
		b.tickNoteFloorPlayer()
		if len(b.noteLeftQueue) != 1 || b.noteLeftQueue[0] != exp {
			t.Fatalf("tick %d: expected [%v], got %v", i, exp, b.noteLeftQueue)
		}
	}
	select {
	case <-player.done:
	default:
		t.Fatalf("expected player.done to be closed after final tick")
	}
}
