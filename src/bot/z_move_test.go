package bot

import (
	"testing"

	"bebot/src/config"

	"github.com/go-gl/mathgl/mgl32"
)

func TestNearestPlayerScanThrottling(t *testing.T) {
	b := &Bot{
		cfg: config.Config{},
		pos: mgl32.Vec3{0, 64, 0},
		mode: modeLookAt,
		players: map[string]player{
			"alice": {id: 1, online: true, position: mgl32.Vec3{0, 64, 5}},  // yaw ~ 0 (+Z)
			"bob":   {id: 2, online: true, position: mgl32.Vec3{10, 64, 0}}, // yaw ~ 270 (+X)
		},
	}

	// Tick 0: initial scan picks alice (distance 5 < 10)
	b.moveTick(nil, false)
	if b.nearestLookAtKey != "alice" {
		t.Fatalf("tick 0: expected nearestLookAtKey=alice, got %q", b.nearestLookAtKey)
	}
	if b.nearestLookAtNextTick != uint64(config.DefaultNearestPlayerScanTicks) {
		t.Fatalf("tick 0: expected next scan at tick %d, got %d", config.DefaultNearestPlayerScanTicks, b.nearestLookAtNextTick)
	}

	// Move bob closer than alice, and move alice slightly to verify intermediate position tracking.
	b.players["bob"] = player{id: 2, online: true, position: mgl32.Vec3{2, 64, 0}}
	b.players["alice"] = player{id: 1, online: true, position: mgl32.Vec3{5, 64, 5}}

	// Ticks 1..4: should keep cached key "alice" without rescanning, while updating yaw toward alice's new pos.
	for i := 1; i < config.DefaultNearestPlayerScanTicks; i++ {
		b.moveTick(nil, false)
		if b.nearestLookAtKey != "alice" {
			t.Fatalf("tick %d: expected cached nearestLookAtKey=alice, got %q", i, b.nearestLookAtKey)
		}
		if b.facingYaw < 300 || b.facingYaw > 330 {
			t.Fatalf("tick %d: expected yaw tracking moved alice (~315), got %f", i, b.facingYaw)
		}
	}

	// Tick 5: scan runs and switches to closer bob.
	b.moveTick(nil, false)
	if b.nearestLookAtKey != "bob" {
		t.Fatalf("tick 5: expected rescan to pick bob, got %q", b.nearestLookAtKey)
	}

	// If cached player bob goes offline on intermediate tick 6, rescan immediately.
	p := b.players["bob"]
	p.online = false
	b.players["bob"] = p
	b.moveTick(nil, false)
	if b.nearestLookAtKey != "alice" {
		t.Fatalf("tick 6: expected immediate fallback scan to alice when bob went offline, got %q", b.nearestLookAtKey)
	}
}

func TestNearestPlayerScanEveryTickWhenConfiguredToOne(t *testing.T) {
	var cfg config.Config
	cfg.Behaviour.NearestPlayerScanTicks = 1
	b := &Bot{
		cfg:  cfg,
		pos:  mgl32.Vec3{0, 64, 0},
		mode: modeLookAt,
		players: map[string]player{
			"alice": {id: 1, online: true, position: mgl32.Vec3{0, 64, 5}},
			"bob":   {id: 2, online: true, position: mgl32.Vec3{10, 64, 0}},
		},
	}

	b.moveTick(nil, false)
	if b.nearestLookAtKey != "alice" {
		t.Fatalf("tick 0: expected alice, got %q", b.nearestLookAtKey)
	}

	b.players["bob"] = player{id: 2, online: true, position: mgl32.Vec3{2, 64, 0}}
	b.moveTick(nil, false)
	if b.nearestLookAtKey != "bob" {
		t.Fatalf("tick 1: expected immediate rescan to bob when interval=1, got %q", b.nearestLookAtKey)
	}
}
