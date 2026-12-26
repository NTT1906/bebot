package pathfind

import (
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// Base move costs calibrated against Bedrock player physics (20 TPS).
const (
	CostWalkCardinal = 1.00
	CostWalkDiagonal = Sqrt2 // ~1.414
	CostStepUp       = 1.60  // Jump initiation + step up
	CostDrop1        = 1.10  // Falling 1 block
	CostDrop2        = 1.60  // Falling 2 blocks
	CostDrop3        = 2.20  // Falling 3 blocks
	CostWaterPenalty = 0.20  // Mild swimming drag penalty (prefers short water shortcuts over land detours)
	CostClimbUp      = 1.20  // Ascending ladder, vine, scaffolding, or water pillar
	CostClimbDown    = 1.00  // Descending ladder, vine, scaffolding, or water pillar
	CostGapJump      = 12.00 // High cost for 1-2 block gap jumps so normal detours are strongly preferred
)

// cardinalOffsets define the 4 horizontal cardinal directions.
var cardinalOffsets = [4][2]int32{
	{0, -1}, // North (-Z)
	{0, 1},  // South (+Z)
	{-1, 0}, // West  (-X)
	{1, 0},  // East  (+X)
}

// diagonalOffsets define the 4 horizontal diagonal directions.
var diagonalOffsets = [4][2]int32{
	{-1, -1}, // North-West
	{1, -1},  // North-East
	{-1, 1},  // South-West
	{1, 1},   // South-East
}

// isPassable returns true if the block does not obstruct the player's bounding box.
func isPassable(t BlockType) bool {
	return t == BlockAir || t == BlockLiquidWater || t == BlockClimbable
}

func isPassableWithOpts(t BlockType, opts SearchOptions) bool {
	return isPassable(t) || (opts.AllowDoors && t == BlockGate)
}

// isStandableSurface returns true if the block provides a solid ground surface.
func isStandableSurface(t BlockType) bool {
	return t == BlockSolid || t == BlockClimbable
}

// isStandingPosValid checks whether a coordinate satisfies player navigation:
//  1. Feet voxel is passable (BlockAir, BlockLiquidWater, or BlockClimbable)
//  2. Head voxel (Y+1) is passable (BlockAir, BlockLiquidWater, or BlockClimbable)
//  3. If feet is in water or climbable (ladder, vine, scaffolding), player can hang/float/climb.
//     If feet is in air, floor voxel (Y-1) must be a standable surface.
func isStandingPosValid(w WorldView, pos protocol.BlockPos) bool {
	return isStandingPosValidWithOpts(w, pos, SearchOptions{})
}

func isStandingPosValidWithOpts(w WorldView, pos protocol.BlockPos, opts SearchOptions) bool {
	feet := w.GetBlockType(pos)
	if !isPassableWithOpts(feet, opts) {
		return false
	}
	head := w.GetBlockType(protocol.BlockPos{pos.X(), pos.Y() + 1, pos.Z()})
	if !isPassableWithOpts(head, opts) {
		return false
	}
	if feet == BlockLiquidWater || feet == BlockClimbable {
		return true // Swimming / floating across water, or clinging to ladder/vine/scaffolding
	}
	floor := w.GetBlockType(protocol.BlockPos{pos.X(), pos.Y() - 1, pos.Z()})
	return isStandableSurface(floor)
}

// GetNeighbors computes all physically legal moves from the current standing voxel.
func GetNeighbors(w WorldView, curr protocol.BlockPos, opts SearchOptions) []Move {
	costs := opts.Weights.normalized()

	// Pre-allocate buffer for maximum expected transitions:
	// 2 vertical climb + 4 cardinal + 4 diagonal + 4 step-up + 12 drops + 8 gap jumps = 34 moves
	moves := make([]Move, 0, 34)

	currX := curr.X()
	currY := curr.Y()
	currZ := curr.Z()

	currFeet := w.GetBlockType(curr)

	// -------------------------------------------------------------------------
	// 0. Vertical Climbing (Water Pillars, Ladders, Scaffolding, Vines)
	// -------------------------------------------------------------------------

	// A. Climb Up (+1 Y)
	up := protocol.BlockPos{currX, currY + 1, currZ}
	upFeet := w.GetBlockType(up)
	upHead := w.GetBlockType(protocol.BlockPos{currX, currY + 2, currZ})

	// Can climb up if:
	// - currently on a climbable block or swimming in water, OR
	// - the voxel directly above is a climbable block (e.g. stepping onto the bottom of a ladder)
	// AND both the target feet and target head are passable.
	canClimbUp := (currFeet == BlockClimbable || upFeet == BlockClimbable ||
		currFeet == BlockLiquidWater || upFeet == BlockLiquidWater) &&
		isPassable(upFeet) && isPassable(upHead)

	if canClimbUp && isStandingPosValid(w, up) {
		cost := costs.ClimbUp
		if currFeet == BlockLiquidWater || upFeet == BlockLiquidWater {
			cost += costs.WaterPenalty
		}
		moves = append(moves, Move{
			From: curr,
			To:   up,
			Type: MoveClimbUp,
			Cost: cost,
		})
	}

	// B. Climb Down (-1 Y)
	down := protocol.BlockPos{currX, currY - 1, currZ}
	downFeet := w.GetBlockType(down)

	// Can climb down if currently on climbable/water, or target below is climbable/water
	canClimbDown := (currFeet == BlockClimbable || downFeet == BlockClimbable ||
		currFeet == BlockLiquidWater || downFeet == BlockLiquidWater) &&
		isPassable(downFeet)

	if canClimbDown && isStandingPosValid(w, down) {
		cost := costs.ClimbDown
		if currFeet == BlockLiquidWater || downFeet == BlockLiquidWater {
			cost += costs.WaterPenalty
		}
		moves = append(moves, Move{
			From: curr,
			To:   down,
			Type: MoveClimbDown,
			Cost: cost,
		})
	}

	// -------------------------------------------------------------------------
	// 1. Cardinal Walks & Step-Ups & Drops
	// -------------------------------------------------------------------------
	for _, off := range cardinalOffsets {
		nx := currX + off[0]
		nz := currZ + off[1]
		targetLevel := protocol.BlockPos{nx, currY, nz}

		// A. Level Cardinal Walk (Y = 0)
		if isStandingPosValidWithOpts(w, targetLevel, opts) {
			cost := costs.WalkCardinal
			feetBT := w.GetBlockType(targetLevel)
			headBT := w.GetBlockType(protocol.BlockPos{nx, currY + 1, nz})
			if feetBT == BlockLiquidWater {
				cost += costs.WaterPenalty
			}
			if feetBT == BlockGate || headBT == BlockGate {
				cost += 1.5
			}
			moves = append(moves, Move{
				From: curr,
				To:   targetLevel,
				Type: MoveWalkCardinal,
				Cost: cost,
			})
		} else {
			// B. Step Up (+1 Y Jump)
			targetUp := protocol.BlockPos{nx, currY + 1, nz}
			if isStandingPosValidWithOpts(w, targetUp, opts) {
				currentHeadroom := w.GetBlockType(protocol.BlockPos{currX, currY + 2, currZ})
				if isPassableWithOpts(currentHeadroom, opts) {
					moves = append(moves, Move{
						From: curr,
						To:   targetUp,
						Type: MoveStepUp,
						Cost: costs.StepUp,
					})
				}
			}

			// B2. Scaffold Bridge across air gap (when auto-scaffold rule is enabled)
			if opts.AllowScaffold {
				feetBT := w.GetBlockType(targetLevel)
				headBT := w.GetBlockType(protocol.BlockPos{nx, currY + 1, nz})
				floorBT := w.GetBlockType(protocol.BlockPos{nx, currY - 1, nz})
				if isPassableWithOpts(feetBT, opts) && isPassableWithOpts(headBT, opts) && floorBT == BlockAir {
					moves = append(moves, Move{
						From: curr,
						To:   targetLevel,
						Type: MoveScaffoldBridge,
						Cost: costs.WalkCardinal + 8.0,
					})
				}
			}

			// C. Drop Down (-1 to -3 Y)
			// Stepping off the edge: target feet at currY must be passable air.
			if opts.AllowDrops {
				stepOffBlock := w.GetBlockType(targetLevel)
				stepOffHead := w.GetBlockType(protocol.BlockPos{nx, currY + 1, nz})
				if isPassableWithOpts(stepOffBlock, opts) && isPassableWithOpts(stepOffHead, opts) {
					// Check drop depths 1, 2, 3
					for drop := int32(1); drop <= 3; drop++ {
						dropPos := protocol.BlockPos{nx, currY - drop, nz}
						// Air or water column between currY and landing must remain passable
						dropType := w.GetBlockType(dropPos)
						if !isPassable(dropType) {
							break // blocked, cannot drop further
						}
						// Check landing: either solid floor below, OR dropping directly into water!
						landingFloor := w.GetBlockType(protocol.BlockPos{nx, currY - drop - 1, nz})
						if isStandableSurface(landingFloor) || dropType == BlockLiquidWater || dropType == BlockClimbable {
							// Valid landing found!
							var dropCost float64
							switch drop {
							case 1:
								dropCost = costs.Drop1
							case 2:
								dropCost = costs.Drop2
							case 3:
								dropCost = costs.Drop3
							}
							if dropType == BlockLiquidWater {
								dropCost += costs.WaterPenalty
							}
							moves = append(moves, Move{
								From: curr,
								To:   dropPos,
								Type: MoveDropDown,
								Cost: dropCost,
							})
							break // Once a floor or water is hit, cannot fall further
						}
					}
				}
			}
		}
	}

	// D. Scaffold Pillar Up (+1 Y) when auto-scaffold is enabled
	if opts.AllowScaffold && currFeet == BlockAir && isPassable(upHead) && isPassable(upFeet) {
		moves = append(moves, Move{
			From: curr,
			To:   up,
			Type: MovePillarUp,
			Cost: costs.StepUp + 8.0,
		})
	}

	// -------------------------------------------------------------------------
	// 2. Diagonal Walks (with Outer Corner Clearance)
	// -------------------------------------------------------------------------
	if opts.AllowDiagonals {
		for _, off := range diagonalOffsets {
			nx := currX + off[0]
			nz := currZ + off[1]
			targetDiag := protocol.BlockPos{nx, currY, nz}

			if isStandingPosValid(w, targetDiag) {
				// Corner clearance rule:
				// An "inner corner squeeze" occurs when BOTH intermediate cardinal columns
				// are blocked at feet or head level (gap = 0 between diagonally touching blocks).
				// A player cannot squeeze diagonally between two touching solid blocks.
				// However, if at least one cardinal column is passable air/water (outer corner),
				// a real player can smoothly navigate past the corner.
				cardinalA := protocol.BlockPos{nx, currY, currZ}
				cardinalB := protocol.BlockPos{currX, currY, nz}

				cardinalABlocked := !isPassable(w.GetBlockType(cardinalA)) ||
					!isPassable(w.GetBlockType(protocol.BlockPos{nx, currY + 1, currZ}))

				cardinalBBlocked := !isPassable(w.GetBlockType(cardinalB)) ||
					!isPassable(w.GetBlockType(protocol.BlockPos{currX, currY + 1, nz}))

				if cardinalABlocked && cardinalBBlocked {
					continue // Squeeze between two solid corners: blocked
				}

				cost := costs.WalkDiagonal
				if w.GetBlockType(targetDiag) == BlockLiquidWater {
					cost += costs.WaterPenalty
				}
				// Slight penalty when rounding an outer corner obstacle to prefer open lines of sight
				if cardinalABlocked || cardinalBBlocked {
					cost += 0.15
				}
				moves = append(moves, Move{
					From: curr,
					To:   targetDiag,
					Type: MoveWalkDiagonal,
					Cost: cost,
				})
			}
		}
	}

	// -------------------------------------------------------------------------
	// 3. 1-2 Block Gap Jumps (Cardinal, Last-Resort High Cost)
	// -------------------------------------------------------------------------
	if opts.AllowGapJumps && currFeet == BlockAir &&
		w.GetBlockType(protocol.BlockPos{currX, currY + 2, currZ}) == BlockAir {
		for _, off := range cardinalOffsets {
			dx, dz := off[0], off[1]
			// Must actually be a gap at k=1 (non-standable floor at currY-1).
			gap1Floor := w.GetBlockType(protocol.BlockPos{currX + dx, currY - 1, currZ + dz})
			if isStandableSurface(gap1Floor) {
				continue
			}

			maxGap := int32(1)
			if opts.AllowSprintGap {
				maxGap = 2
			}
			for gap := int32(1); gap <= maxGap; gap++ {
				// Every block across the gap (feet, head, jump headroom) must be pure air.
				airClear := true
				for k := int32(1); k <= gap; k++ {
					gx, gz := currX+k*dx, currZ+k*dz
					if w.GetBlockType(protocol.BlockPos{gx, currY, gz}) != BlockAir ||
						w.GetBlockType(protocol.BlockPos{gx, currY + 1, gz}) != BlockAir ||
						w.GetBlockType(protocol.BlockPos{gx, currY + 2, gz}) != BlockAir {
						airClear = false
						break
					}
				}
				if !airClear {
					break
				}

				lx, lz := currX+(gap+1)*dx, currZ+(gap+1)*dz
				landing := protocol.BlockPos{lx, currY, lz}
				if w.GetBlockType(landing) == BlockAir &&
					w.GetBlockType(protocol.BlockPos{lx, currY + 1, lz}) == BlockAir &&
					w.GetBlockType(protocol.BlockPos{lx, currY + 2, lz}) == BlockAir &&
					isStandingPosValid(w, landing) {
					cost := costs.GapJump
					if gap == 2 {
						cost = costs.GapJump * 1.5
					}
					moves = append(moves, Move{
						From: curr,
						To:   landing,
						Type: MoveGapJump,
						Cost: cost,
					})
					break // Prefer landing on 1-block gap if available rather than jumping past it
				}
			}
		}
	}

	return moves
}
