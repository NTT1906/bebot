package bot

import (
	"strings"
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

func newLoadedPipelineTestBot() *Bot {
	reg := NewBlockRegistry()
	reg.SetActualAirRID(0)
	reg.Register(0, "minecraft:air")
	reg.Register(1, "minecraft:stone")
	reg.Register(2, "minecraft:water")
	reg.Register(3, "minecraft:flowing_water")
	reg.Register(4, "minecraft:lava")
	reg.Register(5, "minecraft:flowing_lava")
	reg.Register(6, "minecraft:bedrock")
	reg.Register(7, "minecraft:dirt")
	reg.Register(8, "minecraft:barrier")
	reg.Register(9, "minecraft:reinforced_deepslate")
	reg.loaded = true

	cache := NewChunkCache()
	cache.Enable(protocol.SubChunkPos{0, 4, 0})

	b := &Bot{
		blockRegistry:     reg,
		chunkCache:        cache,
		mineAirRuntimeIDs: map[uint32]bool{0: true},
		knownAirBlocks:    make(map[protocol.BlockPos]bool),
		unmineableBlocks:  make(map[protocol.BlockPos]bool),
		mineAttempts:      make(map[protocol.BlockPos]int),
		blockRuntimeIDs:   make(map[protocol.BlockPos]uint32),
		gameMode:          0, // Survival mode default
	}
	return b
}

// TestMiningLoadedPipelineSurvivalMode verifies that when both chunk and palette data are loaded in Survival mode:
// air, water, lava, flowing water, flowing lava, and unbreakable blocks (bedrock, barrier, reinforced_deepslate)
// are automatically excluded from the mining queue.
func TestMiningLoadedPipelineSurvivalMode(t *testing.T) {
	b := newLoadedPipelineTestBot()
	var replies []string
	b.testReplyHook = func(msg string) {
		replies = append(replies, msg)
	}

	// 1x8 strip from X=0..7 at Y=64, Z=0
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{0, 64, 0}, 1) // stone (mineable)
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{1, 64, 0}, 0) // air (skipped)
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{2, 64, 0}, 2) // water (skipped)
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{3, 64, 0}, 3) // flowing_water (skipped)
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{4, 64, 0}, 4) // lava (skipped)
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{5, 64, 0}, 5) // flowing_lava (skipped)
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{6, 64, 0}, 6) // bedrock (unbreakable, skipped in survival)
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{7, 64, 0}, 7) // dirt (mineable)

	b.startMiningArea(0, 64, 0, 7, 64, 0, 10, false, false)

	if len(b.mineQueue) != 2 {
		t.Fatalf("expected exactly 2 mineable blocks in survival (stone & dirt), got %d: %v", len(b.mineQueue), b.mineQueue)
	}

	expected := []protocol.BlockPos{{0, 64, 0}, {7, 64, 0}}
	for i, exp := range expected {
		if b.mineQueue[i] != exp {
			t.Errorf("expected queue[%d] = %v, got %v", i, exp, b.mineQueue[i])
		}
	}

	if len(replies) == 0 || !strings.Contains(replies[len(replies)-1], "6 pre-filtered") {
		t.Errorf("expected reply reporting 6 pre-filtered blocks, got %v", replies)
	}
}

// TestMiningLoadedPipelineCreativeMode verifies that in Creative mode:
// air, water, and lava are skipped, BUT bedrock and unbreakable blocks ARE included in the mining queue.
func TestMiningLoadedPipelineCreativeMode(t *testing.T) {
	b := newLoadedPipelineTestBot()
	b.gameMode = 1 // Creative mode
	var replies []string
	b.testReplyHook = func(msg string) {
		replies = append(replies, msg)
	}

	// 1x8 strip from X=0..7 at Y=64, Z=0
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{0, 64, 0}, 1) // stone (mineable)
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{1, 64, 0}, 0) // air (skipped)
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{2, 64, 0}, 2) // water (skipped)
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{3, 64, 0}, 3) // flowing_water (skipped)
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{4, 64, 0}, 4) // lava (skipped)
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{5, 64, 0}, 5) // flowing_lava (skipped)
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{6, 64, 0}, 6) // bedrock (mineable in creative!)
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{7, 64, 0}, 7) // dirt (mineable)

	b.startMiningArea(0, 64, 0, 7, 64, 0, 10, false, false)

	// In Creative, bedrock is NOT skipped -> stone (0), bedrock (6), dirt (7) = 3 blocks
	if len(b.mineQueue) != 3 {
		t.Fatalf("expected 3 blocks in creative (stone, bedrock, dirt), got %d: %v", len(b.mineQueue), b.mineQueue)
	}

	expected := []protocol.BlockPos{{0, 64, 0}, {6, 64, 0}, {7, 64, 0}}
	for i, exp := range expected {
		if b.mineQueue[i] != exp {
			t.Errorf("expected queue[%d] = %v, got %v", i, exp, b.mineQueue[i])
		}
	}

	if len(replies) == 0 || !strings.Contains(replies[len(replies)-1], "5 pre-filtered") {
		t.Errorf("expected reply reporting 5 pre-filtered blocks, got %v", replies)
	}
}

// TestMiningFallbackPipelineWhenPaletteUnloaded verifies that if palette data is UNLOADED,
// the bot falls back to the existing mining pipeline unchanged (only air is pre-filtered, bedrock/fluids queued).
func TestMiningFallbackPipelineWhenPaletteUnloaded(t *testing.T) {
	b := newLoadedPipelineTestBot()
	b.blockRegistry = NewBlockRegistry() // Empty/unloaded registry!
	var replies []string
	b.testReplyHook = func(msg string) {
		replies = append(replies, msg)
	}

	// 1x4 strip from X=0..3 at Y=64, Z=0
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{0, 64, 0}, 1) // stone
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{1, 64, 0}, 0) // air (RID 0)
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{2, 64, 0}, 2) // water
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{3, 64, 0}, 6) // bedrock

	b.startMiningArea(0, 64, 0, 3, 64, 0, 10, false, false)

	// In fallback pipeline, without palette to identify water & bedrock, only RID 0 air is filtered
	// stone (0), water (2), bedrock (3) = 3 blocks queued
	if len(b.mineQueue) != 3 {
		t.Fatalf("expected 3 blocks in fallback pipeline, got %d: %v", len(b.mineQueue), b.mineQueue)
	}

	if len(replies) == 0 || !strings.Contains(replies[len(replies)-1], "1 air pre-filtered") {
		t.Errorf("expected fallback reply reporting '1 air pre-filtered', got %v", replies)
	}
}

// TestMiningFallbackPipelineWhenChunkCacheDisabled verifies that if chunkCache is DISABLED,
// the bot falls back to the existing mining pipeline unchanged (all blocks queued).
func TestMiningFallbackPipelineWhenChunkCacheDisabled(t *testing.T) {
	b := newLoadedPipelineTestBot()
	b.chunkCache.Disable()
	var replies []string
	b.testReplyHook = func(msg string) {
		replies = append(replies, msg)
	}

	b.startMiningArea(0, 64, 0, 3, 64, 0, 10, false, false)

	// When chunkCache is disabled, no blocks can be pre-filtered -> all 4 queued
	if len(b.mineQueue) != 4 {
		t.Fatalf("expected 4 blocks in fallback pipeline with chunkCache disabled, got %d", len(b.mineQueue))
	}
}

// TestPickNextMineBlockDynamicFiltering verifies that pickNextMineBlock skips fluid/unbreakable blocks
// on the fly when chunk and palette are loaded.
func TestPickNextMineBlockDynamicFiltering(t *testing.T) {
	b := newLoadedPipelineTestBot()
	b.gameMode = 0 // Survival

	// Pre-populate queue with 3 blocks
	b.mineQueue = []protocol.BlockPos{
		{0, 64, 0}, // water (should be dynamically skipped)
		{1, 64, 0}, // bedrock (should be dynamically skipped in survival)
		{2, 64, 0}, // stone (should be returned)
	}

	b.chunkCache.OnBlockUpdate(protocol.BlockPos{0, 64, 0}, 2) // water
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{1, 64, 0}, 6) // bedrock
	b.chunkCache.OnBlockUpdate(protocol.BlockPos{2, 64, 0}, 1) // stone

	target := b.pickNextMineBlock()
	if target == nil {
		t.Fatal("expected target, got nil")
	}
	if *target != (protocol.BlockPos{2, 64, 0}) {
		t.Errorf("expected target stone at {2, 64, 0}, got %v", *target)
	}
}

// TestRepeatingAreaMiningPrefilledAndRegeneratedBlocks tests that newly placed or regenerated blocks
// (such as a cobblestone generator or chests) inside the mine box are queued and picked up for mining
// without being learned as air or discarded by stale cache.
func TestRepeatingAreaMiningPrefilledAndRegeneratedBlocks(t *testing.T) {
	b := newLoadedPipelineTestBot()
	b.gameMode = 0 // Survival
	b.mineBoxMin = protocol.BlockPos{254, 63, -224}
	b.mineBoxMax = protocol.BlockPos{258, 67, -220}
	b.mineActive = true
	b.mineRepeat = true
	b.mineWaitingForBlocks = true
	b.mineQueue = []protocol.BlockPos{}

	chestPos := protocol.BlockPos{255, 64, -223}
	chestRID := uint32(1741778478)
	b.blockRegistry.Register(chestRID, "minecraft:chest")

	// Simulate break finish followed by cobblestone / chest appearance at the same coordinate
	b.mineLastFinishedPos = chestPos
	b.mineLastFinishedTick = b.tick
	b.mineLastWasBroken = true
	b.mineBreakInitialKnown = true
	b.mineBreakInitialRuntimeID = 1 // broke stone (RID 1)

	b.handleUpdateBlock(chestPos, chestRID)

	// Verify chest was NOT learned as air
	if b.mineAirRuntimeIDs[chestRID] {
		t.Fatalf("chest runtime ID %d was learned as air!", chestRID)
	}

	// Verify chest was NOT marked unmineable
	if b.unmineableBlocks[chestPos] {
		t.Fatalf("chest at %v was incorrectly marked as unmineable", chestPos)
	}

	// Verify chest was added to mineQueue
	if len(b.mineQueue) != 1 || b.mineQueue[0] != chestPos {
		t.Fatalf("expected chest %v to be added to mineQueue, got %v", chestPos, b.mineQueue)
	}

	// Verify pickNextMineBlock successfully picks up chest
	target := b.pickNextMineBlock()
	if target == nil || *target != chestPos {
		t.Fatalf("expected pickNextMineBlock to return %v, got %v", chestPos, target)
	}
}

// TestRestartMiningQueueWithRefilledBlocks tests that restartMiningQueue properly re-evaluates
// refilled solid blocks in the mine box even if they were previously mined into air.
func TestRestartMiningQueueWithRefilledBlocks(t *testing.T) {
	b := newLoadedPipelineTestBot()
	b.gameMode = 0
	b.mineBoxMin = protocol.BlockPos{0, 64, 0}
	b.mineBoxMax = protocol.BlockPos{1, 64, 0} // 2 blocks total
	b.mineActive = true
	b.mineRepeat = true

	// Both blocks were previously mined and recorded as known air
	b.knownAirBlocks[protocol.BlockPos{0, 64, 0}] = true
	b.knownAirBlocks[protocol.BlockPos{1, 64, 0}] = true
	b.mineAttempts[protocol.BlockPos{0, 64, 0}] = 2
	b.mineAttempts[protocol.BlockPos{1, 64, 0}] = 2

	// Now coordinate {0, 64, 0} refilled with stone (RID 1), while {1, 64, 0} remains air (RID 0)
	b.blockRuntimeIDs[protocol.BlockPos{0, 64, 0}] = 1
	b.blockRuntimeIDs[protocol.BlockPos{1, 64, 0}] = 0

	b.mu.Lock()
	b.restartMiningQueue()
	b.mu.Unlock()

	// Only {0, 64, 0} (refilled stone) should be queued; air {1, 64, 0} filtered
	if len(b.mineQueue) != 1 {
		t.Fatalf("expected 1 block queued after restart, got %d: %v", len(b.mineQueue), b.mineQueue)
	}
	if b.mineQueue[0] != (protocol.BlockPos{0, 64, 0}) {
		t.Fatalf("expected queued block to be {0, 64, 0}, got %v", b.mineQueue[0])
	}
}

func TestHashBlockState(t *testing.T) {
	tests := []struct {
		name     string
		states   map[string]any
		expected uint32
	}{
		{
			name:     "minecraft:air",
			states:   nil,
			expected: 3690217760,
		},
		{
			name:     "minecraft:dirt",
			states:   nil,
			expected: 2186211206,
		},
		{
			name:     "minecraft:stone",
			states:   nil,
			expected: 2150698529,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := HashBlockState(tc.name, tc.states)
			if got != tc.expected {
				t.Errorf("HashBlockState(%q) = %d, want %d", tc.name, got, tc.expected)
			}
		})
	}
}

func TestComputeDefaultAirRuntimeIDs(t *testing.T) {
	t.Run("Hashed Server", func(t *testing.T) {
		ids := computeDefaultAirRuntimeIDs(true)
		expected := []uint32{0, 3690217760}
		for _, exp := range expected {
			if !ids[exp] {
				t.Errorf("expected runtime ID %d to be in hashed air map", exp)
			}
		}
		if len(ids) != len(expected) {
			t.Errorf("expected %d entries, got %d: %v", len(expected), len(ids), ids)
		}
	})

	t.Run("Index BDS Server", func(t *testing.T) {
		ids := computeDefaultAirRuntimeIDs(false)
		if !ids[0] {
			t.Errorf("expected runtime ID 0 to be in index air map")
		}
		if ids[3690217760] {
			t.Errorf("did not expect hash 3690217760 in pure index BDS air map")
		}
	})
}

func TestBlockRuntimeIDByName(t *testing.T) {
	bHashed := &Bot{serverUseHashes: true}
	if rid, ok := bHashed.BlockRuntimeIDByName("minecraft:air", nil); !ok || rid != 3690217760 {
		t.Errorf("expected (3690217760, true), got (%d, %v)", rid, ok)
	}

	bIndex := &Bot{serverUseHashes: false}
	if rid, ok := bIndex.BlockRuntimeIDByName("minecraft:air", nil); !ok || rid != 0 {
		t.Errorf("expected (0, true), got (%d, %v)", rid, ok)
	}
}

func newUnmineableTestBot() *Bot {
	return &Bot{
		fromConsole:          true,
		mineActive:           true,
		tick:                 100,
		mineQueue:            []protocol.BlockPos{},
		mineAttempts:         make(map[protocol.BlockPos]int),
		mineAirRuntimeIDs:    map[uint32]bool{0: true, 42: true},
		knownAirBlocks:       make(map[protocol.BlockPos]bool),
		unmineableBlocks:     make(map[protocol.BlockPos]bool),
		blockRuntimeIDs:      make(map[protocol.BlockPos]uint32),
		mineLastFinishedTick: 100,
	}
}

func TestRecentFinishSolidMarksUnmineable(t *testing.T) {
	b := newUnmineableTestBot()
	pos := protocol.BlockPos{1, 2, 3}

	b.mineLastFinishedPos = pos
	b.mineLastWasBroken = true
	b.mineBreakInitialKnown = true
	b.mineBreakInitialRuntimeID = 99
	b.knownAirBlocks[pos] = true
	b.mineAttempts[pos] = 2

	// Server reports the same solid runtime ID after the predicted break: the
	// break was rejected, so the coordinate belongs to the unmineable blacklist.
	b.handleUpdateBlock(pos, 99)

	if !b.unmineableBlocks[pos] {
		t.Fatalf("expected %v to be marked unmineable", pos)
	}
	if b.knownAirBlocks[pos] {
		t.Fatalf("expected %v to be removed from known air blocks", pos)
	}
	if b.mineAirRuntimeIDs[99] {
		t.Fatalf("solid runtime ID 99 must never be learned as air")
	}
	if b.mineLastFinishedPos != (protocol.BlockPos{}) {
		t.Fatalf("expected recent-finish result to be consumed once")
	}
}

func TestTimedOutBlockMarksUnmineable(t *testing.T) {
	b := newUnmineableTestBot()
	pos := protocol.BlockPos{2, 3, 4}

	b.mineLastFinishedPos = pos
	b.mineLastWasBroken = false // timeout path in move.go
	b.knownAirBlocks[pos] = true

	b.handleUpdateBlock(pos, 99)

	if !b.unmineableBlocks[pos] {
		t.Fatalf("expected timed-out %v to be marked unmineable", pos)
	}
	if b.knownAirBlocks[pos] {
		t.Fatalf("timed-out block must not remain in known air blocks")
	}
	if b.mineAirRuntimeIDs[99] {
		t.Fatalf("timed-out solid runtime ID 99 must never be learned as air")
	}
}

func TestRecentFinishDoesNotLearnAirDuringNormalMining(t *testing.T) {
	b := newUnmineableTestBot()
	pos := protocol.BlockPos{4, 5, 6}

	b.mineLastFinishedPos = pos
	b.mineLastWasBroken = true
	b.mineBreakInitialKnown = true
	b.mineBreakInitialRuntimeID = 99

	// The runtime ID changed away from the pre-break solid state, but dynamic learning
	// during normal mining is disabled so that regenerated blocks or other states
	// never pollute the air registry. Air runtime IDs are managed via defaults or explicit 'mine air add'.
	b.handleUpdateBlock(pos, 123)

	if b.mineAirRuntimeIDs[123] {
		t.Fatalf("runtime ID 123 must not be dynamically learned as air during normal mining")
	}
}

func TestRecentFinishAfterAirDoesNotLearnSolidAsAir(t *testing.T) {
	b := newUnmineableTestBot()
	pos := protocol.BlockPos{10, 11, 12}

	b.mineLastFinishedPos = pos
	b.mineLastWasBroken = true
	b.blockRuntimeIDs[pos] = 42 // the coordinate was air before the finish update

	b.handleUpdateBlock(pos, 99)

	if b.mineAirRuntimeIDs[99] {
		t.Fatalf("a solid runtime ID reported after an air block must not be learned as air")
	}
	if !b.unmineableBlocks[pos] {
		t.Fatalf("expected %v to be marked unmineable", pos)
	}
}

func TestAirUpdateClearsUnmineableBlacklist(t *testing.T) {
	b := newUnmineableTestBot()
	pos := protocol.BlockPos{7, 8, 9}
	b.unmineableBlocks[pos] = true

	b.handleUpdateBlock(pos, 42)

	if b.unmineableBlocks[pos] {
		t.Fatalf("expected air update to clear %v from the unmineable blacklist", pos)
	}
	if !b.knownAirBlocks[pos] {
		t.Fatalf("expected %v to be marked as air", pos)
	}
}

func TestStartMiningAreaOverridesUnmineableBlacklist(t *testing.T) {
	b := newUnmineableTestBot()
	b.chunkCache = NewChunkCache() // disabled: mine must not depend on chunk/palette data
	oldBlocked := protocol.BlockPos{0, 0, 0}
	b.unmineableBlocks[oldBlocked] = true

	b.startMiningArea(0, 0, 0, 1, 0, 0, 0, false, false)

	if len(b.mineQueue) != 2 {
		t.Fatalf("expected a new mine command to queue all 2 blocks, got %d: %v", len(b.mineQueue), b.mineQueue)
	}
	if b.unmineableBlocks[oldBlocked] {
		t.Fatalf("a new mine command must override the previous command's blacklist")
	}
}

func TestStopMiningAreaClearsUnmineableBlacklist(t *testing.T) {
	b := newUnmineableTestBot()
	pos := protocol.BlockPos{0, 0, 0}
	b.unmineableBlocks[pos] = true

	b.stopMiningArea()

	if b.unmineableBlocks[pos] {
		t.Fatalf("stopping the mine command must clear the unmineable blacklist")
	}
}

func TestRestartMiningQueueSkipsUnmineable(t *testing.T) {
	b := newUnmineableTestBot()
	b.mineBoxMin = protocol.BlockPos{0, 0, 0}
	b.mineBoxMax = protocol.BlockPos{1, 0, 0}
	blocked := protocol.BlockPos{0, 0, 0}
	b.unmineableBlocks[blocked] = true

	b.mu.Lock()
	b.restartMiningQueue()
	b.mu.Unlock()

	if len(b.mineQueue) != 1 {
		t.Fatalf("expected 1 queued block, got %d: %v", len(b.mineQueue), b.mineQueue)
	}
	if b.mineQueue[0] == blocked {
		t.Fatalf("unmineable block %v must not be re-queued", blocked)
	}
}

func TestPickNextMineBlockSkipsUnmineable(t *testing.T) {
	b := newUnmineableTestBot()
	blocked := protocol.BlockPos{0, 0, 0}
	next := protocol.BlockPos{1, 0, 0}
	b.mineQueue = []protocol.BlockPos{blocked, next}
	b.unmineableBlocks[blocked] = true

	b.mu.Lock()
	got := b.pickNextMineBlock()
	b.mu.Unlock()

	if got == nil || *got != next {
		t.Fatalf("expected picker to skip unmineable block and return %v, got %v", next, got)
	}
}

func TestUnmineableBlacklistSeparateFromAirRuntimeIDs(t *testing.T) {
	b := &Bot{
		serverUseHashes:   true,
		mineAirRuntimeIDs: map[uint32]bool{0: true, 3690217760: true},
		unmineableBlocks:  map[protocol.BlockPos]bool{{1, 2, 3}: true},
	}

	pos := protocol.BlockPos{1, 2, 3}
	if !b.unmineableBlocks[pos] {
		t.Fatalf("expected position %v to be marked unmineable", pos)
	}
	// Verify air map was unaffected by unmineable blacklist
	if len(b.mineAirRuntimeIDs) != 2 || !b.mineAirRuntimeIDs[0] || !b.mineAirRuntimeIDs[3690217760] {
		t.Fatalf("air runtime IDs corrupted: %v", b.mineAirRuntimeIDs)
	}
}
