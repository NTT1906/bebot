package pathfind

import (
	"testing"
	"time"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// mockWorld implements WorldView in memory for unit testing.
type mockWorld struct {
	blocks map[protocol.BlockPos]BlockType
}

func newMockWorld() *mockWorld {
	return &mockWorld{blocks: make(map[protocol.BlockPos]BlockType)}
}

func (m *mockWorld) GetBlockType(pos protocol.BlockPos) BlockType {
	if t, ok := m.blocks[pos]; ok {
		return t
	}
	return BlockAir // default to air if unspecified
}

func (m *mockWorld) set(x, y, z int32, t BlockType) {
	m.blocks[protocol.BlockPos{x, y, z}] = t
}

// setFloor sets a flat horizontal solid floor from (x1, z1) to (x2, z2) at floorY.
func (m *mockWorld) setFloor(x1, z1, x2, z2, floorY int32) {
	for x := x1; x <= x2; x++ {
		for z := z1; z <= z2; z++ {
			m.set(x, floorY, z, BlockSolid)
		}
	}
}

// TestPlan_StraightLine tests a basic horizontal walk on flat ground.
func TestPlan_StraightLine(t *testing.T) {
	w := newMockWorld()
	// Flat floor at Y=63
	w.setFloor(0, 0, 10, 0, 63)

	planner := NewPlanner()
	start := protocol.BlockPos{0, 64, 0}
	goal := protocol.BlockPos{5, 64, 0}

	res, ok := planner.Plan(w, start, goal, DefaultSearchOptions())
	if !ok {
		t.Fatalf("expected path to be found, got false")
	}
	if len(res.Nodes) != 6 {
		t.Fatalf("expected 6 nodes in path (start + 5 steps), got %d: %v", len(res.Nodes), res.Nodes)
	}
	if res.Nodes[len(res.Nodes)-1] != goal {
		t.Errorf("expected final node to be %v, got %v", goal, res.Nodes[len(res.Nodes)-1])
	}
}

// TestPlan_ObstacleAvoidance tests navigating around a solid wall.
func TestPlan_ObstacleAvoidance(t *testing.T) {
	w := newMockWorld()
	// Flat floor at Y=63 from X=0..10, Z=-5..5
	w.setFloor(0, -5, 10, 5, 63)

	// Wall at X=5, Z=-2..2 of height 3 (Y=64, 65, 66)
	for z := int32(-2); z <= 2; z++ {
		for y := int32(64); y <= 66; y++ {
			w.set(5, y, z, BlockSolid)
		}
	}

	planner := NewPlanner()
	start := protocol.BlockPos{2, 64, 0}
	goal := protocol.BlockPos{8, 64, 0}

	res, ok := planner.Plan(w, start, goal, DefaultSearchOptions())
	if !ok {
		t.Fatalf("expected path around wall to be found")
	}
	if !res.ReachedGoal {
		t.Errorf("expected ReachedGoal to be true")
	}
	// Check that none of the path nodes intersect the wall
	for _, n := range res.Nodes {
		if n.X() == 5 && n.Z() >= -2 && n.Z() <= 2 {
			t.Errorf("path erroneously intersected wall at %v", n)
		}
	}
}

// TestPlan_CornerClearance verifies that diagonal moves do NOT cut through solid corners.
func TestPlan_CornerClearance(t *testing.T) {
	w := newMockWorld()
	w.setFloor(0, 0, 5, 5, 63)

	// Corner wall layout:
	// Start at (1, 64, 1), Goal at (2, 64, 2)
	// Place solid blocks at both cardinal neighbors: (2, 64, 1) and (1, 64, 2)
	// Diagonal movement from (1,1) to (2,2) should be blocked by corner clearance!
	w.set(2, 64, 1, BlockSolid)
	w.set(2, 65, 1, BlockSolid)
	w.set(1, 64, 2, BlockSolid)
	w.set(1, 65, 2, BlockSolid)

	opts := DefaultSearchOptions()
	opts.AllowDiagonals = true
	neighbors := GetNeighbors(w, protocol.BlockPos{1, 64, 1}, opts)
	for _, m := range neighbors {
		if m.To == (protocol.BlockPos{2, 64, 2}) {
			t.Fatalf("illegal diagonal corner cut allowed: %+v", m)
		}
	}
}

// TestPlan_OuterCornerDiagonalAllowed verifies that diagonal moves around an outer corner
// (only one cardinal obstructed) are allowed.
func TestPlan_OuterCornerDiagonalAllowed(t *testing.T) {
	w := newMockWorld()
	w.setFloor(0, 0, 5, 5, 63)

	// Outer corner layout:
	// Start at (1, 64, 1), Goal at (2, 64, 2)
	// Place solid block at only ONE cardinal neighbor: (2, 64, 1)
	// Other cardinal neighbor (1, 64, 2) remains open air.
	w.set(2, 64, 1, BlockSolid)
	w.set(2, 65, 1, BlockSolid)

	opts := DefaultSearchOptions()
	opts.AllowDiagonals = true
	neighbors := GetNeighbors(w, protocol.BlockPos{1, 64, 1}, opts)
	foundDiag := false
	for _, m := range neighbors {
		if m.To == (protocol.BlockPos{2, 64, 2}) {
			foundDiag = true
			if m.Type != MoveWalkDiagonal {
				t.Errorf("expected move type MoveWalkDiagonal, got %v", m.Type)
			}
			break
		}
	}
	if !foundDiag {
		t.Fatalf("expected outer corner diagonal move to (2, 64, 2) to be allowed, got: %+v", neighbors)
	}
}

// TestPlan_OuterCornerDiagonalWithPit verifies pathfinding when one cardinal has a wall
// and the other cardinal has an air drop/pit, leaving diagonal as the sole valid passage.
func TestPlan_OuterCornerDiagonalWithPit(t *testing.T) {
	w := newMockWorld()
	// Floor at Y=68 under start (250, 69, -214) and target (251, 69, -215)
	w.set(250, 68, -214, BlockSolid)
	w.set(251, 68, -215, BlockSolid)

	// Wall at cardinalA (251, 69, -214)
	w.set(251, 69, -214, BlockSolid)
	w.set(251, 70, -214, BlockSolid)

	// Pit at cardinalB (250, 68, -215) - floor is air, feet and head are air
	// (default mockWorld has BlockAir everywhere not explicitly set)

	start := protocol.BlockPos{250, 69, -214}
	goal := protocol.BlockPos{251, 69, -215}

	planner := NewPlanner()
	opts := DefaultSearchOptions()
	opts.AllowDiagonals = true
	opts.AllowDrops = false // force horizontal traversal

	res, ok := planner.Plan(w, start, goal, opts)
	if !ok {
		t.Fatalf("expected diagonal path around outer corner with pit to be found")
	}
	if len(res.Moves) != 1 || res.Moves[0].Type != MoveWalkDiagonal {
		t.Fatalf("expected 1 MoveWalkDiagonal move, got: %+v", res.Moves)
	}
	if res.Moves[0].To != goal {
		t.Fatalf("expected move to goal %v, got %v", goal, res.Moves[0].To)
	}
}

// TestPlan_StepUpElevation tests ascending 1-block elevation steps.
func TestPlan_StepUpElevation(t *testing.T) {
	w := newMockWorld()
	// Floor 1: X=0..2 at Y=63 (standing Y=64)
	w.setFloor(0, 0, 2, 0, 63)
	// Step Up to Floor 2: X=3..5 at Y=64 (standing Y=65)
	w.setFloor(3, 0, 5, 0, 64)

	planner := NewPlanner()
	start := protocol.BlockPos{1, 64, 0}
	goal := protocol.BlockPos{4, 65, 0}

	res, ok := planner.Plan(w, start, goal, DefaultSearchOptions())
	if !ok {
		t.Fatalf("expected elevation step-up path to be found")
	}
	hasStepUp := false
	for _, m := range res.Moves {
		if m.Type == MoveStepUp {
			hasStepUp = true
			break
		}
	}
	if !hasStepUp {
		t.Errorf("expected at least one MoveStepUp in trajectory, got: %v", res.Moves)
	}
}

// TestPlan_DropDownLimits tests safe 1..3 drops and rejecting unsafe >3 block cliffs.
func TestPlan_DropDownLimits(t *testing.T) {
	w := newMockWorld()
	// High ledge at X=0..1, Y=70 (standing Y=71)
	w.set(0, 70, 0, BlockSolid)
	w.set(1, 70, 0, BlockSolid)

	// Safe 2-block drop: landing at X=2, Y=68 (standing Y=69)
	w.set(2, 68, 0, BlockSolid)

	neighbors := GetNeighbors(w, protocol.BlockPos{1, 71, 0}, DefaultSearchOptions())
	foundDrop := false
	for _, m := range neighbors {
		if m.Type == MoveDropDown && m.To == (protocol.BlockPos{2, 69, 0}) {
			foundDrop = true
			break
		}
	}
	if !foundDrop {
		t.Errorf("expected safe 2-block drop to (2, 69, 0) to be available")
	}

	// Unsafe 5-block cliff: landing at X=0, Y=65 from (0, 71, 0)
	// (Drop is 5 blocks, must be rejected!)
	w.set(0, 71, -1, BlockAir)
	w.set(0, 65, -1, BlockSolid) // 5 blocks down
	neighborsUnsafe := GetNeighbors(w, protocol.BlockPos{0, 71, 0}, DefaultSearchOptions())
	for _, m := range neighborsUnsafe {
		if m.To.Y() <= 66 {
			t.Errorf("unsafe >3 block drop erroneously permitted: %+v", m)
		}
	}
}

// TestPlan_BestEffortFallback verifies that if a goal is unreachable, the planner returns
// the closest accessible node rather than an empty failure.
func TestPlan_BestEffortFallback(t *testing.T) {
	w := newMockWorld()
	// Flat floor at Y=63
	w.setFloor(0, 0, 10, 0, 63)

	// Completely seal off X=5 with bedrock wall from ceiling to floor
	for y := int32(60); y <= 70; y++ {
		w.set(5, y, 0, BlockSolid)
	}

	planner := NewPlanner()
	start := protocol.BlockPos{0, 64, 0}
	unreachableGoal := protocol.BlockPos{8, 64, 0}

	res, ok := planner.Plan(w, start, unreachableGoal, SearchOptions{
		MaxNodes: 100,
		Timeout:  20 * time.Millisecond,
	})
	if ok {
		t.Errorf("expected exact path to be false due to wall, got true")
	}
	if len(res.Nodes) == 0 {
		t.Fatalf("expected best-effort path nodes, got empty")
	}
	// The best-effort path should bring us as close to the wall as possible (X=4)
	lastNode := res.Nodes[len(res.Nodes)-1]
	if lastNode.X() != 4 {
		t.Errorf("expected best-effort path to terminate near obstacle at X=4, got %v", lastNode)
	}
}

// TestPlan_WaterShortcut verifies that with CostWaterPenalty=1.0 (water cost = 2.0),
// a short water path is preferred over a longer detour on land.
func TestPlan_WaterShortcut(t *testing.T) {
	w := newMockWorld()
	// Floor: 7x7 grid from X=0..6, Z=0..6 at Y=63 (standing Y=64)
	w.setFloor(0, 0, 6, 6, 63)

	// Direct path along Z=0: from (0, 64, 0) to (4, 64, 0)
	// Place water at (1, 64, 0) and (2, 64, 0) - length 2 water blocks
	w.set(1, 64, 0, BlockLiquidWater)
	w.set(2, 64, 0, BlockLiquidWater)

	// Land detour would go around via Z=1:
	// (0,0) -> (0,1) -> (1,1) -> (2,1) -> (3,1) -> (3,0) -> (4,0) = 6 land moves (cost 6.0)
	// Water path straight along Z=0:
	// (0,0) -> (1,0)[water] -> (2,0)[water] -> (3,0) -> (4,0)
	// Cost: 2.0 + 2.0 + 1.0 + 1.0 = 6.0 (or with a slightly longer detour, water clearly wins)

	// Let's block Z=1 with obstacles so land detour must go through Z=2:
	w.set(1, 64, 1, BlockSolid)
	w.set(1, 65, 1, BlockSolid)
	w.set(2, 64, 1, BlockSolid)
	w.set(2, 65, 1, BlockSolid)

	// Now land detour around Z=2 has distance ~8, while water path through Z=0 has distance 4 (cost: 1+2+2+1 = 6.0)
	planner := NewPlanner()
	start := protocol.BlockPos{0, 64, 0}
	goal := protocol.BlockPos{4, 64, 0}

	opts := DefaultSearchOptions()
	opts.AllowDiagonals = false // Test cardinal moves

	res, ok := planner.Plan(w, start, goal, opts)
	if !ok {
		t.Fatalf("expected path to be found")
	}

	// Should take the direct water shortcut along Z=0
	for _, n := range res.Nodes {
		if n.Z() != 0 {
			t.Errorf("expected path to take direct water shortcut along Z=0, but diverged to %v (nodes: %v)", n, res.Nodes)
			break
		}
	}
}

// TestPlan_DeepWaterSwimming verifies that the bot can swim across a deep water channel (depth >= 2)
// where floor is also water.
func TestPlan_DeepWaterSwimming(t *testing.T) {
	w := newMockWorld()
	// Left bank: X=0 at Y=64 (floor Y=63 solid)
	w.set(0, 63, 0, BlockSolid)
	// Deep river channel at X=1..3: water at Y=64, Y=63, Y=62 (depth 3 blocks, floor is water!)
	for x := int32(1); x <= 3; x++ {
		w.set(x, 64, 0, BlockLiquidWater)
		w.set(x, 63, 0, BlockLiquidWater)
		w.set(x, 62, 0, BlockLiquidWater)
		w.set(x, 61, 0, BlockSolid) // riverbed deep below
	}
	// Right bank: X=4 at Y=64 (floor Y=63 solid)
	w.set(4, 63, 0, BlockSolid)

	planner := NewPlanner()
	start := protocol.BlockPos{0, 64, 0}
	goal := protocol.BlockPos{4, 64, 0}

	opts := DefaultSearchOptions()
	opts.AllowDiagonals = false

	res, ok := planner.Plan(w, start, goal, opts)
	if !ok {
		t.Fatalf("expected deep water swimming path to be found, got ok=false")
	}
	if len(res.Nodes) != 5 {
		t.Fatalf("expected 5 nodes for straight river crossing, got %d: %v", len(res.Nodes), res.Nodes)
	}
}

func TestWeightsNormalization(t *testing.T) {
	var opts SearchOptions
	n := opts.normalized()
	if n.MaxNodes != 5000 || n.Timeout != 50*time.Millisecond {
		t.Fatalf("unexpected normalized search limits: %+v", n)
	}
	if n.Weights != DefaultWeights() {
		t.Errorf("unset weights should use defaults: %+v", n.Weights)
	}
}

func TestConfiguredWeightsChangeMoveCosts(t *testing.T) {
	w := newMockWorld()
	w.setFloor(0, 0, 2, 0, 63)

	opts := DefaultSearchOptions()
	opts.Weights.WalkCardinal = 5
	neighbors := GetNeighbors(w, protocol.BlockPos{0, 64, 0}, opts)
	found := false
	for _, m := range neighbors {
		if m.Type == MoveWalkCardinal {
			found = true
			if m.Cost != 5 {
				t.Errorf("configured cardinal cost not applied: got %v", m.Cost)
			}
		}
	}
	if !found {
		t.Fatal("expected a cardinal move")
	}
}

func TestConfiguredWeightsChangePlanCostAndHeuristic(t *testing.T) {
	w := newMockWorld()
	w.setFloor(0, 0, 6, 0, 63)

	opts := DefaultSearchOptions()
	opts.Weights.WalkCardinal = 3
	opts.Weights.Vertical = 4
	res, ok := NewPlanner().Plan(w, protocol.BlockPos{0, 64, 0}, protocol.BlockPos{5, 64, 0}, opts)
	if !ok {
		t.Fatal("expected a path")
	}
	if res.Cost != 15 { // 5 cardinal steps * 3
		t.Errorf("expected configured plan cost 15, got %v", res.Cost)
	}

	h := opts.Weights.Heuristic(protocol.BlockPos{0, 64, 0}, protocol.BlockPos{0, 69, 0})
	if h != 20 { // 5 vertical blocks * 4
		t.Errorf("expected configured vertical heuristic 20, got %v", h)
	}
}

// TestPlan_LadderClimbUpAndDown tests ascending and descending vertical ladders.
func TestPlan_LadderClimbUpAndDown(t *testing.T) {
	w := newMockWorld()
	// Ground floor at Y=63
	w.set(0, 63, 0, BlockSolid)
	// Supporting wall at Z=1 for Y=64..67
	for y := int32(64); y <= 67; y++ {
		w.set(0, y, 1, BlockSolid)
		// Ladder attached to wall at Z=0
		w.set(0, y, 0, BlockClimbable)
	}

	planner := NewPlanner()
	opts := DefaultSearchOptions()

	// 1. Ascend ladder from Y=64 to Y=67
	start := protocol.BlockPos{0, 64, 0}
	goal := protocol.BlockPos{0, 67, 0}
	res, ok := planner.Plan(w, start, goal, opts)
	if !ok {
		t.Fatalf("expected ladder climb path to be found")
	}
	if len(res.Moves) != 3 {
		t.Fatalf("expected 3 climb up moves, got %d: %+v", len(res.Moves), res.Moves)
	}
	for i, m := range res.Moves {
		if m.Type != MoveClimbUp {
			t.Errorf("move %d: expected MoveClimbUp, got %v", i, m.Type)
		}
	}

	// 2. Descend ladder from Y=67 to Y=64
	resDown, okDown := planner.Plan(w, goal, start, opts)
	if !okDown {
		t.Fatalf("expected ladder descent path to be found")
	}
	if len(resDown.Moves) != 3 {
		t.Fatalf("expected 3 climb down moves, got %d: %+v", len(resDown.Moves), resDown.Moves)
	}
	for i, m := range resDown.Moves {
		if m.Type != MoveClimbDown {
			t.Errorf("move %d: expected MoveClimbDown, got %v", i, m.Type)
		}
	}
}

// TestPlan_WaterPillarAscend tests swimming up a vertical water column.
func TestPlan_WaterPillarAscend(t *testing.T) {
	w := newMockWorld()
	// Solid basin floor at Y=63
	w.set(0, 63, 0, BlockSolid)
	// Water column at (0, Y, 0) for Y=64..68
	for y := int32(64); y <= 68; y++ {
		w.set(0, y, 0, BlockLiquidWater)
	}

	planner := NewPlanner()
	opts := DefaultSearchOptions()
	start := protocol.BlockPos{0, 64, 0}
	goal := protocol.BlockPos{0, 68, 0}

	res, ok := planner.Plan(w, start, goal, opts)
	if !ok {
		t.Fatalf("expected water pillar ascent path to be found")
	}
	if len(res.Moves) != 4 {
		t.Fatalf("expected 4 climb up moves in water pillar, got %d: %+v", len(res.Moves), res.Moves)
	}
	for i, m := range res.Moves {
		if m.Type != MoveClimbUp {
			t.Errorf("move %d: expected MoveClimbUp, got %v", i, m.Type)
		}
	}
}

// TestPlan_ScaffoldingAndVines tests climbing scaffolding and vine blocks.
func TestPlan_ScaffoldingAndVines(t *testing.T) {
	// Scaffolding tower
	w := newMockWorld()
	w.set(0, 63, 0, BlockSolid)
	for y := int32(64); y <= 66; y++ {
		w.set(0, y, 0, BlockClimbable) // scaffolding
	}

	planner := NewPlanner()
	opts := DefaultSearchOptions()
	res, ok := planner.Plan(w, protocol.BlockPos{0, 64, 0}, protocol.BlockPos{0, 66, 0}, opts)
	if !ok {
		t.Fatalf("expected scaffolding climb path to be found")
	}
	if len(res.Moves) != 2 {
		t.Fatalf("expected 2 moves, got %d: %+v", len(res.Moves), res.Moves)
	}
	if res.Moves[0].Type != MoveClimbUp || res.Moves[1].Type != MoveClimbUp {
		t.Errorf("expected MoveClimbUp for scaffolding, got: %+v", res.Moves)
	}
}

// TestPlan_LadderStepOffOntoPlatform tests ascending a ladder and stepping off onto an elevated platform.
func TestPlan_LadderStepOffOntoPlatform(t *testing.T) {
	w := newMockWorld()
	w.set(0, 63, 0, BlockSolid)
	// Ladder at (0, 64..66, 0)
	w.set(0, 64, 0, BlockClimbable)
	w.set(0, 65, 0, BlockClimbable)
	w.set(0, 66, 0, BlockClimbable)
	// Supporting wall at (0, 64..66, 1)
	w.set(0, 64, 1, BlockSolid)
	w.set(0, 65, 1, BlockSolid)
	w.set(0, 66, 1, BlockSolid)
	// Elevated platform at (1, 66, 0) with solid floor at Y=65
	w.set(1, 65, 0, BlockSolid)

	planner := NewPlanner()
	opts := DefaultSearchOptions()
	// Start at bottom of ladder, goal on elevated platform
	start := protocol.BlockPos{0, 64, 0}
	goal := protocol.BlockPos{1, 66, 0}

	res, ok := planner.Plan(w, start, goal, opts)
	if !ok {
		t.Fatalf("expected path from ladder to platform to be found")
	}
	// Expected: ClimbUp moves up the ladder, then WalkCardinal onto platform
	if len(res.Moves) < 2 {
		t.Fatalf("expected at least 2 moves, got %d: %+v", len(res.Moves), res.Moves)
	}
	hasClimb := false
	for _, m := range res.Moves {
		if m.Type == MoveClimbUp {
			hasClimb = true
			break
		}
	}
	if !hasClimb {
		t.Errorf("expected at least one MoveClimbUp, got: %+v", res.Moves)
	}
	lastMove := res.Moves[len(res.Moves)-1]
	if lastMove.To != goal {
		t.Errorf("expected last move to reach goal %v, got %v", goal, lastMove.To)
	}
}

func TestPlan_GapJump1And2Blocks(t *testing.T) {
	planner := NewPlanner()
	opts := DefaultSearchOptions()

	// 1-block gap: stand at (0, 64, 0), air gap at (1, 63, 0), land at (2, 64, 0)
	w1 := newMockWorld()
	w1.set(0, 63, 0, BlockSolid)
	w1.set(2, 63, 0, BlockSolid)
	res, ok := planner.Plan(w1, protocol.BlockPos{0, 64, 0}, protocol.BlockPos{2, 64, 0}, opts)
	if !ok || len(res.Moves) != 1 || res.Moves[0].Type != MoveGapJump {
		t.Fatalf("expected 1-block MoveGapJump, got ok=%v moves=%+v", ok, res.Moves)
	}

	// 2-block gap: stand at (0, 64, 0), air gap at x=1,2, land at (3, 64, 0)
	w2 := newMockWorld()
	w2.set(0, 63, 0, BlockSolid)
	w2.set(3, 63, 0, BlockSolid)
	res, ok = planner.Plan(w2, protocol.BlockPos{0, 64, 0}, protocol.BlockPos{3, 64, 0}, opts)
	if !ok || len(res.Moves) != 1 || res.Moves[0].Type != MoveGapJump {
		t.Fatalf("expected 2-block MoveGapJump, got ok=%v moves=%+v", ok, res.Moves)
	}

	// 3-block gap should NOT be jumped
	w3 := newMockWorld()
	w3.set(0, 63, 0, BlockSolid)
	w3.set(4, 63, 0, BlockSolid)
	_, ok = planner.Plan(w3, protocol.BlockPos{0, 64, 0}, protocol.BlockPos{4, 64, 0}, opts)
	if ok {
		t.Fatalf("expected 3-block gap to be unreachable")
	}

	// Blocked headroom (ceiling at Y=66 over gap) should NOT be jumped
	wLow := newMockWorld()
	wLow.set(0, 63, 0, BlockSolid)
	wLow.set(2, 63, 0, BlockSolid)
	wLow.set(1, 66, 0, BlockSolid)
	_, ok = planner.Plan(wLow, protocol.BlockPos{0, 64, 0}, protocol.BlockPos{2, 64, 0}, opts)
	if ok {
		t.Fatalf("expected gap with low ceiling (Y+2 solid) to be rejected")
	}

	// Water in gap (not pure air) should NOT be jumped as MoveGapJump
	wWater := newMockWorld()
	wWater.set(0, 63, 0, BlockSolid)
	wWater.set(1, 64, 0, BlockLiquidWater)
	wWater.set(2, 63, 0, BlockSolid)
	res, ok = planner.Plan(wWater, protocol.BlockPos{0, 64, 0}, protocol.BlockPos{2, 64, 0}, opts)
	if ok && len(res.Moves) > 0 && res.Moves[0].Type == MoveGapJump {
		t.Fatalf("expected water in gap to not use MoveGapJump")
	}
}

func TestPlan_GapJumpHighWeightPrefersDetour(t *testing.T) {
	w := newMockWorld()
	// Direct path has 1-block gap at x=1
	w.set(0, 63, 0, BlockSolid)
	w.set(2, 63, 0, BlockSolid)
	// Safe 4-step walk detour around z=1 (cost 4.0 << GapJump 12.0)
	w.set(0, 63, 1, BlockSolid)
	w.set(1, 63, 1, BlockSolid)
	w.set(2, 63, 1, BlockSolid)

	planner := NewPlanner()
	res, ok := planner.Plan(w, protocol.BlockPos{0, 64, 0}, protocol.BlockPos{2, 64, 0}, DefaultSearchOptions())
	if !ok {
		t.Fatalf("expected detour path to succeed")
	}
	for _, m := range res.Moves {
		if m.Type == MoveGapJump {
			t.Fatalf("expected high-weight gap jump to be avoided when detour exists, got %+v", res.Moves)
		}
	}
}

func TestPlan_DoorGateRule(t *testing.T) {
	w := newMockWorld()
	for x := int32(0); x <= 2; x++ {
		w.set(x, 63, 0, BlockSolid)
	}
	w.set(1, 64, 0, BlockGate)
	w.set(1, 65, 0, BlockGate)

	planner := NewPlanner()
	optsOff := DefaultSearchOptions()
	if _, ok := planner.Plan(w, protocol.BlockPos{0, 64, 0}, protocol.BlockPos{2, 64, 0}, optsOff); ok {
		t.Fatalf("expected path through BlockGate to fail when AllowDoors=false")
	}

	optsOn := DefaultSearchOptions()
	optsOn.AllowDoors = true
	res, ok := planner.Plan(w, protocol.BlockPos{0, 64, 0}, protocol.BlockPos{2, 64, 0}, optsOn)
	if !ok || !res.ReachedGoal {
		t.Fatalf("expected path through BlockGate to succeed when AllowDoors=true, got ok=%v res=%+v", ok, res)
	}
}

func TestPlan_ScaffoldBridgeAndPillar(t *testing.T) {
	w := newMockWorld()
	// 3-block air gap (too wide to jump) from x=0 to x=4, then goal 2 blocks up at (4, 66, 0)
	w.set(0, 63, 0, BlockSolid)
	w.set(4, 65, 0, BlockSolid)

	planner := NewPlanner()
	opts := DefaultSearchOptions()
	opts.AllowScaffold = true

	res, ok := planner.Plan(w, protocol.BlockPos{0, 64, 0}, protocol.BlockPos{4, 66, 0}, opts)
	if !ok || !res.ReachedGoal {
		t.Fatalf("expected scaffold bridge+pillar to reach (4,66,0), got ok=%v res=%+v", ok, res)
	}
	hasBridge := false
	hasPillar := false
	for _, m := range res.Moves {
		if m.Type == MoveScaffoldBridge {
			hasBridge = true
		}
		if m.Type == MovePillarUp {
			hasPillar = true
		}
	}
	if !hasBridge || !hasPillar {
		t.Fatalf("expected both MoveScaffoldBridge and MovePillarUp, got %+v", res.Moves)
	}
}
