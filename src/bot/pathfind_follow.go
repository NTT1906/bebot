package bot

import (
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"bebot/src/config"
	"bebot/src/pathfind"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// StartPath initiates an autonomous 3D path search and begins following it.
func (b *Bot) StartPath(target protocol.BlockPos, playerName string) {
	b.startPath(target, playerName)
}

// StopPath stops any active pathfinding navigation and halts movement.
func (b *Bot) StopPath() bool {
	return b.stopPath()
}

// IsPathActive returns true if the bot is currently navigating a path.
func (b *Bot) IsPathActive() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pathActive
}

// ensurePathfindingData verifies the two data sources pathfinding relies on.
// Unless auto-load is enabled, every missing prerequisite is reported to the
// user (like `palette status` / `chunk status`) instead of being silently fixed.
func (b *Bot) ensurePathfindingData(autoLoad bool) bool {
	paletteLoaded := b.blockRegistry != nil && b.blockRegistry.IsLoaded()
	chunksLoaded := b.chunkCache != nil && b.chunkCache.IsEnabled()
	if paletteLoaded && chunksLoaded {
		return true
	}

	var missing []string
	if !paletteLoaded {
		missing = append(missing, "[BlockPalette] Palette is not loaded. Run 'bebot palette load' first.")
	}
	if !chunksLoaded {
		missing = append(missing, "[ChunkCache] Chunk data is not loaded. Run 'bebot chunk load' first.")
	}
	if !autoLoad {
		b.reply(strings.Join(missing, "\n"))
		return false
	}

	if !paletteLoaded {
		if _, _, err := b.LoadPalette(); err != nil {
			b.reply(fmt.Sprintf("[BlockPalette] Failed to auto-load palette: %v", err))
			return false
		}
	}
	if !chunksLoaded {
		if b.chunkCache == nil {
			b.chunkCache = NewChunkCache()
		}
		b.mu.Lock()
		pos := b.pos
		b.mu.Unlock()
		subPos := protocol.SubChunkPos{
			int32(math.Floor(float64(pos.X()))) >> 4,
			int32(math.Floor(float64(pos.Y()))) >> 4,
			int32(math.Floor(float64(pos.Z()))) >> 4,
		}
		b.chunkCache.Enable(subPos)
		if offsets := b.chunkCache.MissingOffsets(); len(offsets) > 0 {
			b.requestSubChunks(subPos, offsets)
		}
		b.reply("[Bebot] Loading terrain chunks around bot...")
		b.mu.Lock()
		connected := b.conn != nil
		b.mu.Unlock()
		if connected {
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				if len(b.chunkCache.MissingOffsets()) == 0 {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
	} else if len(b.chunkCache.MissingOffsets()) > 0 {
		b.mu.Lock()
		connected := b.conn != nil
		b.mu.Unlock()
		if connected {
			deadline := time.Now().Add(1500 * time.Millisecond)
			for time.Now().Before(deadline) {
				if len(b.chunkCache.MissingOffsets()) == 0 {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
	}
	return true
}

// startPath plans and starts following a 3D path toward target.
func (b *Bot) startPath(target protocol.BlockPos, playerName string) {
	if !b.ensurePathfindingData(config.PathfindingAutoLoadOn(b.cfg)) {
		return
	}

	b.mu.Lock()
	curPos := b.pos
	b.mu.Unlock()
	subPos := protocol.SubChunkPos{
		int32(math.Floor(float64(curPos.X()))) >> 4,
		int32(math.Floor(float64(curPos.Y()))) >> 4,
		int32(math.Floor(float64(curPos.Z()))) >> 4,
	}

	// Keep the window centered on the bot when it has already entered a new sub-chunk.
	if b.chunkCache != nil && b.chunkCache.IsEnabled() && b.chunkCache.Center() != subPos {
		b.chunkCache.ShiftCenter(subPos)
		if missing := b.chunkCache.MissingOffsets(); len(missing) > 0 {
			b.requestSubChunks(subPos, missing)
		}
	}

	wv := NewBotWorldView(b)
	b.mu.Lock()
	if b.pathPlanner == nil {
		b.pathPlanner = pathfind.NewPlanner()
	}
	startVec := b.pos
	b.mu.Unlock()

	startNode := wv.FindStandingNode(vec3ToBlockPos(startVec))
	goalNode := wv.FindGoalNode(target)

	if startNode == goalNode {
		b.reply(fmt.Sprintf("[Bebot] Already at destination! (<%d, %d, %d>)", target.X(), target.Y(), target.Z()))
		return
	}

	if playerName != "" {
		b.reply(fmt.Sprintf("[Bebot] Planning path to %s at <%d, %d, %d>...", playerName, target.X(), target.Y(), target.Z()))
	} else {
		b.reply(fmt.Sprintf("[Bebot] Planning path to <%d, %d, %d>...", target.X(), target.Y(), target.Z()))
	}

	res, _ := b.pathPlanner.Plan(wv, startNode, goalNode, b.pathSearchOptions())
	if len(res.Nodes) <= 1 {
		b.mu.Lock()
		cont := b.pathContinue
		alreadySent := b.pathContinueStuckSent
		if cont {
			b.pathContinueWaiting = true
			b.pathContinueRetryTick = b.tick + b.cfg.PathfindingContinueRetryTicks()
			b.pathContinueStuckSinceTick = b.tick
			b.pathContinueStuckSent = true
			b.mode = modeIdle
			b.moving = false
		}
		b.mu.Unlock()
		if !cont || !alreadySent {
			if cont {
				b.reply(fmt.Sprintf("[Bebot] Stuck: cannot find a path to <%d, %d, %d> yet; idling until unblocked...", target.X(), target.Y(), target.Z()))
			} else {
				b.reply(fmt.Sprintf("[Bebot] Cannot find a path to <%d, %d, %d> (blocked or terrain not loaded).", target.X(), target.Y(), target.Z()))
			}
		}
		return
	}

	b.mu.Lock()
	b.pathActive = true
	b.pathMoves = res.Moves
	b.pathNodes = res.Nodes
	b.pathIndex = 0
	b.pathTargetPos = target
	b.pathTargetName = playerName
	b.pathStuckTicks = 0
	b.pathNodeTicks = 0
	b.pathReplanCount = 0
	b.pathChunkWaitTicks = 0
	tDx := float64(target.X()) + 0.5 - float64(b.pos.X())
	tDy := float64(target.Y()) + 0.5 - float64(b.pos.Y())
	tDz := float64(target.Z()) + 0.5 - float64(b.pos.Z())
	b.pathTargetMinDist = math.Sqrt(tDx*tDx + tDy*tDy + tDz*tDz)
	b.pathLastPos = b.pos
	b.mode = modeMoving
	b.followTarget = ""
	b.mimicTarget = ""
	b.lookAtTarget = ""
	b.lookAtPos = nil

	// If starting node is already occupied by the bot, start navigating directly towards the next waypoint
	wpIdx := 0
	if len(res.Nodes) > 1 {
		wpIdx = 1
	}
	b.pathIndex = wpIdx
	curWP := res.Nodes[wpIdx]
	eyeOff := botEyeOffset(b.pos)
	b.moveTarget = mgl32.Vec3{float32(curWP.X()) + 0.5, float32(curWP.Y()) + eyeOff, float32(curWP.Z()) + 0.5}
	silentLogs := config.PathfindingSilentLogsOn(b.cfg)
	b.mu.Unlock()

	if !silentLogs {
		log.Printf("bebot: path planned to <%d, %d, %d> (%d nodes, cost %.1f): %v\n",
			target.X(), target.Y(), target.Z(), len(res.Nodes), res.Cost, res.Nodes)
	}

	if res.ReachedGoal {
		b.reply(fmt.Sprintf("[Bebot] Path found: %d nodes (length: %.1fm). Navigating...", len(res.Nodes), res.Cost))
	} else {
		lastNode := res.Nodes[len(res.Nodes)-1]
		dist := math.Sqrt(float64(
			(lastNode.X()-target.X())*(lastNode.X()-target.X()) +
				(lastNode.Y()-target.Y())*(lastNode.Y()-target.Y()) +
				(lastNode.Z()-target.Z())*(lastNode.Z()-target.Z()),
		))
		b.reply(fmt.Sprintf("[Bebot] Planning segment 1 towards <%d, %d, %d> (%d nodes to chunk edge, %.1fm remaining). Navigating...",
			target.X(), target.Y(), target.Z(), len(res.Nodes), dist))
	}
}

// stopPath cancels active pathfinding and restores idle mode.
func (b *Bot) stopPath() bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	wasActive := b.pathActive || b.pathContinue
	b.pathActive = false
	b.pathContinue = false
	b.pathContinueWaiting = false
	b.pathContinuePlayer = ""
	b.pathContinueStuckSent = false
	b.pathMoves = nil
	b.pathNodes = nil
	b.pathIndex = 0
	b.pathTargetName = ""
	b.pathStuckTicks = 0
	b.pathNodeTicks = 0
	b.pathReplanCount = 0
	b.pathChunkWaitTicks = 0
	b.pathGapJumpSprint = false
	if b.mode == modeMoving && wasActive {
		b.mode = modeIdle
		b.moving = false
	}
	return wasActive
}

// appendFeetDebugMap appends the 9x9 feet-level diagnostic map only when
// running in debug mode (-debug / tracePackets) and silent_logs is false.
func appendFeetDebugMap(msg string, wv pathfind.WorldView, botPos mgl32.Vec3, target protocol.BlockPos, silentLogs bool) string {
	if !tracePackets || silentLogs {
		return msg
	}
	return msg + "\n" + formatFeetDebugMap(wv, vec3ToBlockPos(botPos), target)
}

func (b *Bot) tryInteractDoorLocked(pos protocol.BlockPos) {
	if b.placePending != nil || b.conn == nil {
		return
	}
	if pos == b.lastDoorInteractPos && b.tick-b.lastDoorInteractTick < 15 {
		return
	}
	b.lastDoorInteractPos = pos
	b.lastDoorInteractTick = b.tick
	face := determineBlockFace(b.pos, pos)
	rid, ridOK := b.blockRuntimeIDs[pos]
	if !ridOK && b.chunkCache != nil && b.chunkCache.IsEnabled() {
		rid, _ = b.chunkCache.BlockAt(pos)
	}
	b.placePending = &protocol.UseItemTransactionData{
		ActionType:       protocol.UseItemActionClickBlock,
		TriggerType:      protocol.TriggerTypePlayerInput,
		BlockPosition:    pos,
		BlockFace:        face,
		HotBarSlot:       int32(b.hotbarSlot),
		HeldItem:         b.heldItem,
		Position:         b.pos,
		ClickedPosition:  faceClickPosition(face),
		BlockRuntimeID:   rid,
		ClientPrediction: protocol.ClientPredictionSuccess,
	}
	b.placePendingSwing = true
}

func (b *Bot) tryScaffoldPlaceLocked(targetPos protocol.BlockPos) {
	if b.placePending != nil || b.conn == nil {
		return
	}
	if targetPos == b.lastScaffoldPos && b.tick-b.lastScaffoldTick < 4 {
		return
	}
	heldName := b.itemNameLocked(b.heldItem.Stack.ItemType.NetworkID)
	if b.heldItem.Stack.Count == 0 || !isPlaceableBlockItem(heldName, b.heldItem) {
		foundHotbar := -1
		for i := 0; i < 9 && i < len(b.inventory); i++ {
			item := b.inventory[i]
			if item.Stack.Count > 0 && isPlaceableBlockItem(b.itemNameLocked(item.Stack.ItemType.NetworkID), item) {
				foundHotbar = i
				break
			}
		}
		if foundHotbar < 0 {
			return
		}
		b.hotbarSlot = byte(foundHotbar)
		b.heldItem = b.inventory[foundHotbar]
		go b.selectHotbarQuiet(byte(foundHotbar))
	}

	// Find an adjacent non-air neighbor block to click against.
	neighbors := []struct {
		off  protocol.BlockPos
		face int32
	}{
		{protocol.BlockPos{0, -1, 0}, 1},
		{protocol.BlockPos{-1, 0, 0}, 5},
		{protocol.BlockPos{1, 0, 0}, 4},
		{protocol.BlockPos{0, 0, -1}, 3},
		{protocol.BlockPos{0, 0, 1}, 2},
		{protocol.BlockPos{0, 1, 0}, 0},
	}
	clickedPos := targetPos
	clickedFace := int32(1)
	var neighborRID uint32
	for _, nb := range neighbors {
		np := protocol.BlockPos{targetPos.X() + nb.off.X(), targetPos.Y() + nb.off.Y(), targetPos.Z() + nb.off.Z()}
		if b.getBlockTypeLocked(np) != pathfind.BlockAir {
			clickedPos = np
			clickedFace = nb.face
			var nrOK bool
			neighborRID, nrOK = b.blockRuntimeIDs[np]
			if !nrOK && b.chunkCache != nil && b.chunkCache.IsEnabled() {
				neighborRID, _ = b.chunkCache.BlockAt(np)
			}
			break
		}
	}

	b.lastScaffoldPos = targetPos
	b.lastScaffoldTick = b.tick
	b.placePending = &protocol.UseItemTransactionData{
		ActionType:       protocol.UseItemActionClickBlock,
		TriggerType:      protocol.TriggerTypePlayerInput,
		BlockPosition:    clickedPos,
		BlockFace:        clickedFace,
		HotBarSlot:       int32(b.hotbarSlot),
		HeldItem:         b.heldItem,
		Position:         b.pos,
		ClickedPosition:  faceClickPosition(clickedFace),
		BlockRuntimeID:   neighborRID,
		ClientPrediction: protocol.ClientPredictionSuccess,
	}
	b.placePendingSwing = true
}

// formatFeetDebugMap constructs a 9x9 top-down ASCII map at bot feet level.
// Legend: bot '=', target '+', air 'o', else 'x'.
func formatFeetDebugMap(wv pathfind.WorldView, botFeet protocol.BlockPos, target protocol.BlockPos) string {
	var sb strings.Builder
	bx := botFeet.X()
	by := botFeet.Y()
	bz := botFeet.Z()

	sb.WriteString(fmt.Sprintf("[Bebot] Feet debug map (Y=%d, center <%d,%d>):\n", by, bx, bz))
	for dz := int32(-4); dz <= 4; dz++ {
		for dx := int32(-4); dx <= 4; dx++ {
			pos := protocol.BlockPos{bx + dx, by, bz + dz}
			if dx == 0 && dz == 0 {
				sb.WriteByte('=')
			} else if target != (protocol.BlockPos{}) && pos.X() == target.X() && pos.Z() == target.Z() {
				sb.WriteByte('+')
			} else if wv != nil {
				bt := wv.GetBlockType(pos)
				switch bt {
				case pathfind.BlockAir:
					sb.WriteByte('o')
				case pathfind.BlockClimbable:
					sb.WriteByte('H')
				case pathfind.BlockLiquidWater:
					sb.WriteByte('~')
				default:
					sb.WriteByte('x')
				}
			} else {
				sb.WriteByte('x')
			}
		}
		if dz < 4 {
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

// pathFollowTick updates path waypoint tracking and kinematic jumps.
// Manages internal synchronization safely without holding locks during A* planner searches.
// Returns whether jump input should be triggered, and an optional status message to reply.
func (b *Bot) pathFollowTick(c *minecraft.Conn) (jump bool, replyMsg string) {
	b.mu.Lock()
	if !b.pathActive || len(b.pathNodes) == 0 {
		b.mu.Unlock()
		return false, ""
	}

	// Dynamic player tracking: replan if player moves > 3 blocks away or changes elevation in 3D
	if b.pathTargetName != "" {
		if targetPlayer, ok := b.players[strings.ToLower(b.pathTargetName)]; ok && (targetPlayer.id != 0 || targetPlayer.hasLocation) {
			playerPos := vec3ToBlockPos(targetPlayer.position)
			dx := playerPos.X() - b.pathTargetPos.X()
			dy := playerPos.Y() - b.pathTargetPos.Y()
			dz := playerPos.Z() - b.pathTargetPos.Z()
			if dx*dx+dy*dy+dz*dz > 9 || math.Abs(float64(dy)) >= 2 {
				target := playerPos
				botPos := b.pos
				planner := b.pathPlanner
				b.pathTargetPos = target
				b.mu.Unlock()

				wv := NewBotWorldView(b)
				startNode := wv.FindStandingNode(vec3ToBlockPos(botPos))
				goalNode := wv.FindGoalNode(target)
				res, _ := planner.Plan(wv, startNode, goalNode, b.pathSearchOptions())

				b.mu.Lock()
				if len(res.Nodes) > 0 && b.pathActive {
					b.pathNodes = res.Nodes
					b.pathMoves = res.Moves
					wpIdx := 0
					if len(res.Nodes) > 1 {
						wpIdx = 1
					}
					b.pathIndex = wpIdx
					b.pathStuckTicks = 0
					b.pathNodeTicks = 0
					b.pathReplanCount = 0
					curWP := res.Nodes[wpIdx]
					replanEyeOff := botEyeOffset(b.pos)
					b.moveTarget = mgl32.Vec3{float32(curWP.X()) + 0.5, float32(curWP.Y()) + replanEyeOff, float32(curWP.Z()) + 0.5}
				}
			}
		}
	}

	// Proactive mid-segment re-plan when following a moving player in continue mode
	if b.pathContinue && b.pathContinuePlayer != "" && b.tick%20 == 0 {
		if pl, ok := b.players[strings.ToLower(b.pathContinuePlayer)]; ok && pl.online && (pl.hasLocation || pl.id != 0) {
			newTarget := vec3ToBlockPos(pl.position)
			pdx := float64(newTarget.X() - b.pathTargetPos.X())
			pdy := float64(newTarget.Y() - b.pathTargetPos.Y())
			pdz := float64(newTarget.Z() - b.pathTargetPos.Z())
			if math.Sqrt(pdx*pdx+pdy*pdy+pdz*pdz) > 5.0 {
				botPos := b.pos
				planner := b.pathPlanner
				b.mu.Unlock()
				wv := NewBotWorldView(b)
				startNode := wv.FindStandingNode(vec3ToBlockPos(botPos))
				goalNode := wv.FindGoalNode(newTarget)
				res, _ := planner.Plan(wv, startNode, goalNode, b.pathSearchOptions())
				b.mu.Lock()
				if len(res.Nodes) > 1 && b.pathActive {
					b.pathNodes = res.Nodes
					b.pathMoves = res.Moves
					b.pathIndex = 1
					b.pathTargetPos = newTarget
					b.pathContinueTarget = newTarget
					b.pathNodeTicks = 0
					b.pathStuckTicks = 0
					b.pathReplanCount = 0
					curWP := res.Nodes[1]
					eyeOff := botEyeOffset(b.pos)
					b.moveTarget = mgl32.Vec3{float32(curWP.X()) + 0.5, float32(curWP.Y()) + eyeOff, float32(curWP.Z()) + 0.5}
				}
			}
		}
	}

	// Completion check for current path segment
	if b.pathIndex >= len(b.pathNodes) {
		return b.onSegmentCompleteLocked()
	}

	curWP := b.pathNodes[b.pathIndex]
	eyeOff := botEyeOffset(b.pos)
	targetVec := mgl32.Vec3{float32(curWP.X()) + 0.5, float32(curWP.Y()) + eyeOff, float32(curWP.Z()) + 0.5}

	dx := targetVec.X() - b.pos.X()
	dy := targetVec.Y() - b.pos.Y()
	dz := targetVec.Z() - b.pos.Z()
	hDist := float32(math.Sqrt(float64(dx*dx + dz*dz)))
	vDist := float32(math.Abs(float64(dy)))

	// Step-up & climb jump check: trigger jump when approaching a +1 Y elevation transition or climbing
	isStepUpMove := false
	isClimbUpMove := false
	isClimbDownMove := false
	isGapJumpMove := false
	var curMove pathfind.Move
	if b.pathIndex > 0 && b.pathIndex-1 < len(b.pathMoves) {
		curMove = b.pathMoves[b.pathIndex-1]
		mType := curMove.Type
		isStepUpMove = mType == pathfind.MoveStepUp
		isClimbUpMove = mType == pathfind.MoveClimbUp
		isClimbDownMove = mType == pathfind.MoveClimbDown
		isGapJumpMove = mType == pathfind.MoveGapJump
	}
	b.pathGapJumpSprint = isGapJumpMove && b.canGapJumpLocked()

	curFeet := vec3ToBlockPos(b.pos)
	curFeetType := b.getBlockTypeLocked(curFeet)
	wpFeet := curWP
	wpFeetType := b.getBlockTypeLocked(wpFeet)
	isClimbWP := isClimbUpMove || isClimbDownMove ||
		curFeetType == pathfind.BlockClimbable || curFeetType == pathfind.BlockLiquidWater ||
		wpFeetType == pathfind.BlockClimbable || wpFeetType == pathfind.BlockLiquidWater

	// Check if waypoint reached:
	// For vertical climbing moves (ladder/vine/scaffolding/water), allow relaxed horizontal arrival (0.65m)
	// so the bot doesn't get blocked by ladder bounding-box offsets against the wall,
	// and vertical arrival within 0.85m.
	hArrival := float32(0.45)
	vArrival := float32(0.80)
	if isClimbWP {
		hArrival = 0.65
		vArrival = 0.85
	}

	if hDist < hArrival && vDist < vArrival {
		b.pathIndex++
		b.pathNodeTicks = 0
		b.pathStuckTicks = 0
		b.pathLastPos = b.pos

		// Only reset replan failure counter when genuine forward progress is made towards the destination
		tDx := float64(b.pathTargetPos.X()) + 0.5 - float64(b.pos.X())
		tDy := float64(b.pathTargetPos.Y()) + float64(eyeOff) - float64(b.pos.Y())
		tDz := float64(b.pathTargetPos.Z()) + 0.5 - float64(b.pos.Z())
		curDistToTarget := math.Sqrt(tDx*tDx + tDy*tDy + tDz*tDz)
		if curDistToTarget < b.pathTargetMinDist-0.5 {
			b.pathTargetMinDist = curDistToTarget
			b.pathReplanCount = 0
		}

		if b.pathIndex >= len(b.pathNodes) {
			return b.onSegmentCompleteLocked()
		}
		curWP = b.pathNodes[b.pathIndex]
		targetVec = mgl32.Vec3{float32(curWP.X()) + 0.5, float32(curWP.Y()) + eyeOff, float32(curWP.Z()) + 0.5}
		dx = targetVec.X() - b.pos.X()
		dy = targetVec.Y() - b.pos.Y()
		dz = targetVec.Z() - b.pos.Z()
		hDist = float32(math.Sqrt(float64(dx*dx + dz*dz)))
		vDist = float32(math.Abs(float64(dy)))
	}

	// Update movement destination and mode
	b.moveTarget = targetVec
	b.mode = modeMoving

	isHigherWP := float32(curWP.Y())+eyeOff > b.pos.Y()+0.3
	if (isStepUpMove || isClimbUpMove || curMove.Type == pathfind.MovePillarUp || isHigherWP) && (hDist <= 1.25 || isClimbUpMove || curMove.Type == pathfind.MovePillarUp) {
		jump = true
	}
	if config.RuleAutoDoorsOn(b.cfg) {
		if wpFeetType == pathfind.BlockGate {
			b.tryInteractDoorLocked(curWP)
		} else if b.getBlockTypeLocked(protocol.BlockPos{curWP.X(), curWP.Y() + 1, curWP.Z()}) == pathfind.BlockGate {
			b.tryInteractDoorLocked(protocol.BlockPos{curWP.X(), curWP.Y() + 1, curWP.Z()})
		}
	}
	if config.RuleAutoScaffoldOn(b.cfg) {
		switch curMove.Type {
		case pathfind.MoveScaffoldBridge:
			supportPos := protocol.BlockPos{curWP.X(), curWP.Y() - 1, curWP.Z()}
			if b.getBlockTypeLocked(supportPos) == pathfind.BlockAir {
				b.tryScaffoldPlaceLocked(supportPos)
			}
		case pathfind.MovePillarUp:
			if b.pos.Y()-(float32(curMove.From.Y())+eyeOff) >= 0.70 && b.getBlockTypeLocked(curMove.From) == pathfind.BlockAir {
				b.tryScaffoldPlaceLocked(curMove.From)
			}
		}
	}
	if isGapJumpMove {
		fromCenterX := float32(curMove.From.X()) + 0.5
		fromCenterZ := float32(curMove.From.Z()) + 0.5
		fx := b.pos.X() - fromCenterX
		fz := b.pos.Z() - fromCenterZ
		fromDist := float32(math.Sqrt(float64(fx*fx + fz*fz)))
		// Trigger jump as the bot approaches/leaves the takeoff block edge at takeoff elevation.
		if fromDist >= 0.25 && math.Abs(float64(b.pos.Y()-(float32(curMove.From.Y())+eyeOff))) < 0.35 {
			jump = true
		}
	}

	// In-water buoyancy & climbable hold: jump continuously to climb up ladder/vine/scaffolding or swim at surface
	if curFeetType == pathfind.BlockLiquidWater || (curFeetType == pathfind.BlockClimbable && isHigherWP) {
		jump = true
	}

	// Anti-stuck and node progress timeout detection.
	// For vertical climbing nodes (such as 10-block ladder climbs), climbing takes 10+ ticks per node.
	// Allow longer timeout (100 ticks = 5.0s) so normal climbing progress doesn't falsely trigger replan.
	b.pathNodeTicks++
	progress := b.pos.Sub(b.pathLastPos)
	progressLen := float32(math.Sqrt(float64(progress.Dot(progress))))
	if progressLen < 0.02 {
		b.pathStuckTicks++
	} else {
		b.pathStuckTicks = 0
		b.pathLastPos = b.pos
	}

	nodeTimeoutTicks := 50
	if isClimbWP {
		nodeTimeoutTicks = 100
	}

	// If position is stalled for 25 ticks (1.25s) or failed to reach next node in timeout, trigger replan
	if b.pathStuckTicks >= 25 || b.pathNodeTicks >= nodeTimeoutTicks {
		b.pathReplanCount++
		b.pathStuckTicks = 0
		b.pathNodeTicks = 0
		target := b.pathTargetPos

		// If failed to reach next node after 3 replan attempts, give up and broadcast
		if b.pathReplanCount > 3 {
			b.pathActive = false
			b.mode = modeIdle
			b.moving = false
			b.pathReplanCount = 0
			botPos := b.pos
			silentLogs := config.PathfindingSilentLogsOn(b.cfg)
			cont := b.pathContinue
			alreadySent := b.pathContinueStuckSent
			if cont {
				b.pathContinueWaiting = true
				b.pathContinueRetryTick = b.tick + b.cfg.PathfindingContinueRetryTicks()
				b.pathContinueStuckSinceTick = b.tick
				b.pathContinueStuckSent = true
			}
			b.mu.Unlock()

			if cont {
				if alreadySent {
					return false, ""
				}
				return false, fmt.Sprintf("[Bebot] Stuck trying to reach <%d, %d, %d>; idling until unblocked...", target.X(), target.Y(), target.Z())
			}
			wv := NewBotWorldView(b)
			msg := fmt.Sprintf("[Bebot] Cannot reach destination <%d, %d, %d>! Failed to make progress after multiple replan attempts, giving up.",
				target.X(), target.Y(), target.Z())
			return false, appendFeetDebugMap(msg, wv, botPos, target, silentLogs)
		}

		if !config.PathfindingSilentLogsOn(b.cfg) {
			log.Printf("bebot: stuck or node timeout at (%.2f, %.2f, %.2f) following path, replan attempt %d/3 to %v\n",
				b.pos.X(), b.pos.Y(), b.pos.Z(), b.pathReplanCount, target)
		}
		botPos := b.pos
		planner := b.pathPlanner
		b.mu.Unlock()

		wv := NewBotWorldView(b)
		startNode := wv.FindStandingNode(vec3ToBlockPos(botPos))
		goalNode := wv.FindGoalNode(target)
		res, _ := planner.Plan(wv, startNode, goalNode, b.pathSearchOptions())

		b.mu.Lock()
		if len(res.Nodes) > 1 && b.pathActive {
			b.pathNodes = res.Nodes
			b.pathMoves = res.Moves
			wpIdx := 1
			b.pathIndex = wpIdx
			curWP := res.Nodes[wpIdx]
			replanEyeOff := botEyeOffset(b.pos)
			b.moveTarget = mgl32.Vec3{float32(curWP.X()) + 0.5, float32(curWP.Y()) + replanEyeOff, float32(curWP.Z()) + 0.5}
			attempt := b.pathReplanCount
			b.mu.Unlock()
			return jump, fmt.Sprintf("[Bebot] Re-pathfinding (attempt %d/3) to <%d, %d, %d>...",
				attempt, target.X(), target.Y(), target.Z())
		} else {
			b.pathActive = false
			b.mode = modeIdle
			b.moving = false
			b.pathReplanCount = 0
			silentLogs := config.PathfindingSilentLogsOn(b.cfg)
			cont := b.pathContinue
			alreadySent := b.pathContinueStuckSent
			if cont {
				b.pathContinueWaiting = true
				b.pathContinueRetryTick = b.tick + b.cfg.PathfindingContinueRetryTicks()
				b.pathContinueStuckSinceTick = b.tick
				b.pathContinueStuckSent = true
			}
			b.mu.Unlock()

			if cont {
				if alreadySent {
					return false, ""
				}
				return false, fmt.Sprintf("[Bebot] Path blocked towards <%d, %d, %d>; idling until unblocked...", target.X(), target.Y(), target.Z())
			}
			msg := fmt.Sprintf("[Bebot] Path blocked! Could not find detour to destination <%d, %d, %d>.",
				target.X(), target.Y(), target.Z())
			return false, appendFeetDebugMap(msg, wv, botPos, target, silentLogs)
		}
	}

	b.mu.Unlock()
	return jump, ""
}

// onSegmentCompleteLocked evaluates whether the final destination has been reached
// in X, Y, and Z, or if a multi-chunk continuation segment should be planned. Must be called with b.mu held;
// releases b.mu before returning.
func (b *Bot) onSegmentCompleteLocked() (jump bool, replyMsg string) {
	if len(b.pathNodes) == 0 {
		b.pathActive = false
		b.mode = modeIdle
		b.moving = false
		b.mu.Unlock()
		return false, ""
	}

	target := b.pathTargetPos
	curBlock := vec3ToBlockPos(b.pos)

	// Distance from bot's current standing position to the destination in 3D: X, Y, and Z
	dx := float64(target.X() - curBlock.X())
	dy := float64(target.Y() - curBlock.Y())
	dz := float64(target.Z() - curBlock.Z())
	hDistToFinal := math.Sqrt(dx*dx + dz*dz)
	vDistToFinal := math.Abs(dy)

	// Reached destination only when staying close to target in X, Y, and Z:
	// horizontal distance <= 1.25 blocks and vertical elevation <= 1.0 block.
	if hDistToFinal <= 1.25 && vDistToFinal <= 1.0 {
		b.pathActive = false
		b.mode = modeIdle
		b.moving = false
		if b.patrolActive {
			return b.advancePatrolLocked()
		}
		if b.pathContinue && b.pathContinuePlayer != "" {
			b.pathContinueWaiting = true
			b.pathContinueStuckSent = false
			b.pathContinueRetryTick = b.tick + 10
			pName := b.pathContinuePlayer
			b.mu.Unlock()
			return false, fmt.Sprintf("[Bebot] Reached %s; continuing to follow if they move...", pName)
		}
		b.pathContinue = false
		b.mu.Unlock()
		return false, fmt.Sprintf("[Bebot] Destination reached! (<%d, %d, %d>)", target.X(), target.Y(), target.Z())
	}

	// Reached the edge of the previous chunk window or need to ascend/descend;
	// automatically plan the next segment towards b.pathTargetPos.
	botPos := b.pos
	planner := b.pathPlanner
	playerName := b.pathTargetName
	b.mu.Unlock()

	wv := NewBotWorldView(b)
	startNode := wv.FindStandingNode(vec3ToBlockPos(botPos))
	goalNode := wv.FindGoalNode(target)
	nextRes, _ := planner.Plan(wv, startNode, goalNode, b.pathSearchOptions())

	b.mu.Lock()
	if len(nextRes.Nodes) > 1 && b.pathActive {
		b.pathNodes = nextRes.Nodes
		b.pathMoves = nextRes.Moves
		b.pathIndex = 1
		b.pathStuckTicks = 0
		b.pathNodeTicks = 0
		b.pathReplanCount = 0
		b.pathChunkWaitTicks = 0
		nextWP := nextRes.Nodes[1]
		eyeOff := botEyeOffset(b.pos)
		tDx := float64(target.X()) + 0.5 - float64(b.pos.X())
		tDy := float64(target.Y()) + float64(eyeOff) - float64(b.pos.Y())
		tDz := float64(target.Z()) + 0.5 - float64(b.pos.Z())
		b.pathTargetMinDist = math.Sqrt(tDx*tDx + tDy*tDy + tDz*tDz)
		b.moveTarget = mgl32.Vec3{float32(nextWP.X()) + 0.5, float32(nextWP.Y()) + eyeOff, float32(nextWP.Z()) + 0.5}
		b.mu.Unlock()

		if nextRes.ReachedGoal {
			return false, fmt.Sprintf("[Bebot] Destination in sight! Navigating final %d nodes to <%d, %d, %d>...",
				len(nextRes.Nodes), target.X(), target.Y(), target.Z())
		}
		distToFinal := math.Sqrt(dx*dx + dy*dy + dz*dz)
		return false, fmt.Sprintf("[Bebot] Continuing towards <%d, %d, %d> (next segment: %d nodes, %.1fm remaining)...",
			target.X(), target.Y(), target.Z(), len(nextRes.Nodes), distToFinal)
	}

	// Check if sub-chunks in the shifted window are still streaming in from the server.
	if b.chunkCache != nil && b.chunkCache.IsEnabled() && (b.conn != nil || b.testAllowChunkWait) {
		if missing := b.chunkCache.MissingOffsets(); len(missing) > 0 && b.pathChunkWaitTicks < 40 {
			waitTicks := b.pathChunkWaitTicks
			b.pathChunkWaitTicks++
			b.moving = false
			center := b.chunkCache.Center()
			b.mu.Unlock()
			if waitTicks == 0 {
				b.requestSubChunks(center, missing)
			}
			return false, ""
		}
	}

	// No further progress could be made
	missingCount := 0
	if b.chunkCache != nil && b.chunkCache.IsEnabled() {
		missingCount = len(b.chunkCache.MissingOffsets())
	}
	b.pathActive = false
	b.mode = modeIdle
	b.moving = false
	botPos = b.pos
	hunger := b.hunger
	hungerKnown := b.hungerKnown
	silentLogs := config.PathfindingSilentLogsOn(b.cfg)
	cont := b.pathContinue
	alreadySent := b.pathContinueStuckSent
	if cont {
		b.pathContinueWaiting = true
		b.pathContinueRetryTick = b.tick + b.cfg.PathfindingContinueRetryTicks()
		b.pathContinueStuckSinceTick = b.tick
		b.pathContinueStuckSent = true
	}
	b.mu.Unlock()
	if cont {
		if alreadySent {
			return false, ""
		}
		return false, fmt.Sprintf("[Bebot] Stuck at <%d, %d, %d> towards <%d, %d, %d>; idling until unblocked...",
			curBlock.X(), curBlock.Y(), curBlock.Z(), target.X(), target.Y(), target.Z())
	}
	opts := b.pathSearchOptions()
	if !silentLogs {
		log.Printf("bebot: path segment stopped at %v towards %v (allowGapJumps=%v hunger=%.1f known=%v missingSubChunks=%d)\n",
			curBlock, target, opts.AllowGapJumps, hunger, hungerKnown, missingCount)
	}
	distToFinal := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if playerName != "" {
		msg := fmt.Sprintf("[Bebot] Stopped near %s at <%d, %d, %d> (dist: %.1fm).",
			playerName, curBlock.X(), curBlock.Y(), curBlock.Z(), distToFinal)
		return false, appendFeetDebugMap(msg, wv, botPos, target, silentLogs)
	}
	msg := fmt.Sprintf("[Bebot] Cannot progress further towards <%d, %d, %d> (reached <%d, %d, %d>, %.1fm away, blocked or unmapped terrain).",
		target.X(), target.Y(), target.Z(), curBlock.X(), curBlock.Y(), curBlock.Z(), distToFinal)
	return false, appendFeetDebugMap(msg, wv, botPos, target, silentLogs)
}

// tickPathContinue retries blocked paths or re-paths toward a moving player
// when `goto ... true` (continue mode) is idling.
func (b *Bot) tickPathContinue() {
	b.mu.Lock()
	if !b.pathContinue || !b.pathContinueWaiting || b.pathActive || b.tick < b.pathContinueRetryTick {
		b.mu.Unlock()
		return
	}
	retryTicks := b.cfg.PathfindingContinueRetryTicks()
	if b.pathContinueStuckSent && b.pathContinueStuckSinceTick > 0 && b.tick-b.pathContinueStuckSinceTick >= 600 && retryTicks < 80 {
		// Slow down retries to 4s after 30s stuck to reduce A* CPU usage.
		retryTicks = 80
	}
	b.pathContinueRetryTick = b.tick + retryTicks
	target := b.pathContinueTarget
	playerName := b.pathContinuePlayer
	botPos := b.pos
	stuck := b.pathContinueStuckSent
	if playerName != "" {
		if pl, ok := b.players[strings.ToLower(playerName)]; ok && pl.online && (pl.hasLocation || pl.id != 0) {
			target = vec3ToBlockPos(pl.position)
			b.pathContinueTarget = target
		}
	}
	planner := b.pathPlanner
	cc := b.chunkCache
	b.mu.Unlock()

	if !stuck && playerName != "" {
		dx := float64(target.X()) + 0.5 - float64(botPos.X())
		dy := float64(target.Y()) - float64(botPos.Y())
		dz := float64(target.Z()) + 0.5 - float64(botPos.Z())
		if math.Sqrt(dx*dx+dy*dy+dz*dz) < 2.0 {
			return
		}
	}

	if cc != nil && cc.IsEnabled() {
		if missing := cc.MissingOffsets(); len(missing) > 0 {
			b.requestSubChunks(cc.Center(), missing)
		}
	}
	if planner == nil {
		return
	}
	wv := NewBotWorldView(b)
	startNode := wv.FindStandingNode(vec3ToBlockPos(botPos))
	goalNode := wv.FindGoalNode(target)
	res, _ := planner.Plan(wv, startNode, goalNode, b.pathSearchOptions())
	if len(res.Nodes) <= 1 {
		return
	}

	b.mu.Lock()
	if !b.pathContinue || !b.pathContinueWaiting || b.pathActive {
		b.mu.Unlock()
		return
	}
	b.pathContinueWaiting = false
	b.pathContinueStuckSent = false
	b.pathActive = true
	b.pathMoves = res.Moves
	b.pathNodes = res.Nodes
	b.pathIndex = 1
	b.pathTargetPos = target
	b.pathTargetName = playerName
	b.pathStuckTicks = 0
	b.pathNodeTicks = 0
	b.pathReplanCount = 0
	b.pathChunkWaitTicks = 0
	b.pathLastPos = b.pos
	curWP := res.Nodes[1]
	eyeOff := botEyeOffset(b.pos)
	b.moveTarget = mgl32.Vec3{float32(curWP.X()) + 0.5, float32(curWP.Y()) + eyeOff, float32(curWP.Z()) + 0.5}
	b.mode = modeMoving
	b.mu.Unlock()

	b.reply(fmt.Sprintf("[Bebot] Resuming path towards <%d, %d, %d> (%d nodes).", target.X(), target.Y(), target.Z(), len(res.Nodes)))
}
