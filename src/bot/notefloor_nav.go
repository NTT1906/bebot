package bot

import (
	"context"
	"math"
	"time"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// noteFloorInteractReach returns the measured server-side reach for tuning/playing note blocks.
func (b *Bot) noteFloorInteractReach() float32 {
	return 7.5
}

// noteFloorBuildReach returns the stricter server-side reach for placing/breaking blocks.
// Must match place.go's reach check (5.0 survival / 7.0 creative) so spots picked for
// building don't get rejected by placeBlockInternal.
func (b *Bot) noteFloorBuildReach() float32 {
	b.mu.Lock()
	gm := b.gameMode
	b.mu.Unlock()
	if gm == 1 || gm == 4 {
		return 7.0
	}
	return 5.0
}

func (b *Bot) noteFloorMaxReach() float32 {
	return b.noteFloorInteractReach()
}

func isPosWithinReach(eyePos mgl32.Vec3, pos protocol.BlockPos, maxReach float32) bool {
	center := mgl32.Vec3{float32(pos.X()) + 0.5, float32(pos.Y()) + 0.5, float32(pos.Z()) + 0.5}
	diff := center.Sub(eyePos)
	return diff.Dot(diff) <= maxReach*maxReach
}

// computeNoteFloorOrigin returns the bot's starting position, or if blocks are
// provided and the floor centroid is closer to the bot's current position, prefers
// staying anchored at the starting position so playback reaches the floor.
func (b *Bot) computeNoteFloorOrigin(blocks []protocol.BlockPos) mgl32.Vec3 {
	b.mu.Lock()
	origin := b.pos
	b.mu.Unlock()
	_ = blocks
	return origin
}

// pickStandTargetNear chooses a block position between pos and origin that keeps
// the bot as close to origin/center as possible while bringing pos within maxReach.
func pickStandTargetNear(origin mgl32.Vec3, pos protocol.BlockPos, maxReach float32) protocol.BlockPos {
	center := mgl32.Vec3{float32(pos.X()) + 0.5, float32(pos.Y()) + 0.5, float32(pos.Z()) + 0.5}
	dir := origin.Sub(center)
	dist := float32(math.Sqrt(float64(dir.Dot(dir))))
	feetY := int32(math.Floor(float64(origin.Y()) - 1.62))
	if dist <= 0.001 {
		return protocol.BlockPos{pos.X(), feetY, pos.Z()}
	}
	// Aim to sit just inside maxReach (0.6 block margin) on the line back toward origin.
	desired := maxReach - 0.6
	if desired < 1.5 {
		desired = 1.5
	}
	if desired > dist {
		desired = dist
	}
	scale := desired / dist
	target := center.Add(dir.Mul(scale))
	return protocol.BlockPos{
		int32(math.Floor(float64(target.X()))),
		feetY,
		int32(math.Floor(float64(target.Z()))),
	}
}

// ensureReachableForNoteBlock checks if pos is already within interact reach (7.5m);
// if so, it returns (false, true) without moving. Only when out of reach does it
// pathfind toward a spot between pos and origin, stopping as soon as pos enters reach.
func (b *Bot) ensureReachableForNoteBlock(ctx context.Context, pos protocol.BlockPos, origin mgl32.Vec3) (moved bool, ok bool) {
	return b.ensureReachableWithLimit(ctx, pos, origin, b.noteFloorInteractReach())
}

// ensureReachableForBuild uses the stricter block-placement reach (5.5m survival / 7.0m creative).
func (b *Bot) ensureReachableForBuild(ctx context.Context, pos protocol.BlockPos, origin mgl32.Vec3) (moved bool, ok bool) {
	return b.ensureReachableWithLimit(ctx, pos, origin, b.noteFloorBuildReach())
}

func (b *Bot) ensureReachableWithLimit(ctx context.Context, pos protocol.BlockPos, origin mgl32.Vec3, maxReach float32) (moved bool, ok bool) {
	b.mu.Lock()
	curPos := b.pos
	connected := b.conn != nil
	b.mu.Unlock()

	if isPosWithinReach(curPos, pos, maxReach) {
		return false, true
	}
	if !connected {
		return false, false
	}

	target := pickStandTargetNear(origin, pos, maxReach)
	b.StartPath(target, "")
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			b.StopPath()
			return true, false
		}
		b.mu.Lock()
		curPos = b.pos
		b.mu.Unlock()
		if isPosWithinReach(curPos, pos, maxReach) {
			b.StopPath()
			return true, true
		}
		if !b.IsPathActive() {
			break
		}
		select {
		case <-ctx.Done():
			b.StopPath()
			return true, false
		case <-time.After(50 * time.Millisecond):
		}
	}
	b.StopPath()
	b.mu.Lock()
	curPos = b.pos
	b.mu.Unlock()
	return true, isPosWithinReach(curPos, pos, maxReach)
}

// returnToOriginIfMoved walks back toward origin after a repositioned build/tune pass.
func (b *Bot) returnToOriginIfMoved(ctx context.Context, origin mgl32.Vec3, moved bool) {
	if !moved || ctx.Err() != nil {
		return
	}
	b.mu.Lock()
	curPos := b.pos
	connected := b.conn != nil
	b.mu.Unlock()
	if !connected {
		return
	}
	dx := curPos.X() - origin.X()
	dz := curPos.Z() - origin.Z()
	if dx*dx+dz*dz <= 0.75*0.75 {
		return
	}

	feetY := int32(math.Floor(float64(origin.Y()) - 1.62))
	target := protocol.BlockPos{
		int32(math.Floor(float64(origin.X()))),
		feetY,
		int32(math.Floor(float64(origin.Z()))),
	}
	b.StartPath(target, "")
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			b.StopPath()
			return
		}
		b.mu.Lock()
		curPos = b.pos
		b.mu.Unlock()
		dx = curPos.X() - origin.X()
		dz = curPos.Z() - origin.Z()
		if dx*dx+dz*dz <= 0.75*0.75 {
			b.StopPath()
			return
		}
		if !b.IsPathActive() {
			break
		}
		select {
		case <-ctx.Done():
			b.StopPath()
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
	b.StopPath()
}
