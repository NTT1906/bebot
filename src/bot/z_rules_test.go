package bot

import (
	"path/filepath"
	"strings"
	"testing"

	"bebot/src/config"
	"bebot/src/waypoint"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

func TestRuleCmdAndAliases(t *testing.T) {
	var replies []string
	b := &Bot{
		fromConsole: true,
		testReplyHook: func(msg string) {
			replies = append(replies, msg)
		},
	}

	b.command("rule list")
	if !strings.Contains(replies[len(replies)-1], "auto-respawn = <default: false>") {
		t.Fatalf("expected auto-respawn default in rule list, got %q", replies[len(replies)-1])
	}

	b.command("rule set auto-respawn true")
	if !config.RuleAutoRespawnOn(b.cfg) {
		t.Fatalf("expected RuleAutoRespawnOn=true after rule set")
	}
	if !strings.Contains(replies[len(replies)-1], "auto-respawn = true *") {
		t.Fatalf("expected dirty indicator *, got %q", replies[len(replies)-1])
	}

	b.command("rule set auto_eat on")
	if !config.RuleAutoEatOn(b.cfg) {
		t.Fatalf("expected RuleAutoEatOn=true with snake_case + 'on'")
	}

	b.command("rule set auto-respawn ~")
	if config.RuleAutoRespawnOn(b.cfg) || b.cfg.Behaviour.Rules.AutoRespawn != nil {
		t.Fatalf("expected ~ to reset auto-respawn to nil/false")
	}
}

func TestArmorSlotAndTier(t *testing.T) {
	slot, tierN, ok := armorSlotAndTier("minecraft:netherite_chestplate")
	if !ok || slot != 1 || tierN <= 0 {
		t.Fatalf("unexpected netherite chestplate parse: slot=%d tier=%d ok=%v", slot, tierN, ok)
	}
	slotD, tierD, ok := armorSlotAndTier("minecraft:diamond_chestplate")
	if !ok || slotD != 1 || tierN <= tierD {
		t.Fatalf("expected netherite (%d) > diamond (%d)", tierN, tierD)
	}
	if _, _, ok := armorSlotAndTier("minecraft:stick"); ok {
		t.Fatalf("expected stick not to parse as armor")
	}
}

func TestRecordDeathWaypoint(t *testing.T) {
	tmp := t.TempDir()
	b := &Bot{
		pos:                  mgl32.Vec3{123.4, 65.0, -456.7},
		offlineUUIDPath:      filepath.Join(tmp, "offline_uuid.json"),
		blockPalettePath:     "",
		cfg:                  config.Config{},
		deathSavedForRespawn: false,
	}
	b.mu.Lock()
	b.recordDeathWaypointLocked()
	wp, ok := b.waypoints["death"]
	b.mu.Unlock()
	if !ok {
		t.Fatalf("expected 'death' waypoint to be recorded")
	}
	if wp.X != 123.4 || wp.Y != 65.0 || wp.Z != -456.7 {
		t.Fatalf("unexpected death waypoint coords: %+v", wp)
	}
}

func TestAutoDoorsAndScaffoldRulesDefaultOff(t *testing.T) {
	var replies []string
	b := &Bot{
		fromConsole: true,
		testReplyHook: func(msg string) {
			replies = append(replies, msg)
		},
	}
	if config.RuleAutoDoorsOn(b.cfg) || config.RuleAutoScaffoldOn(b.cfg) {
		t.Fatalf("expected auto-doors and auto-scaffold to default to false")
	}
	b.command("rule set auto-doors true")
	b.command("rule set auto-scaffold true")
	b.command("rule set auto-tool true")
	b.command("rule set durability-guard true")
	if !config.RuleAutoDoorsOn(b.cfg) || !config.RuleAutoScaffoldOn(b.cfg) ||
		!config.RuleAutoToolOn(b.cfg) || !config.RuleDurabilityGuardOn(b.cfg) {
		t.Fatalf("expected rule set to enable auto-doors, auto-scaffold, auto-tool, and durability-guard")
	}
}

func TestPatrolAndStashState(t *testing.T) {
	var replies []string
	b := &Bot{
		fromConsole: true,
		waypoints: map[string]waypoint.Waypoint{
			"a":     {X: 10, Y: 64, Z: 10},
			"b":     {X: 20, Y: 64, Z: 20},
			"chest": {X: 5, Y: 64, Z: 5},
		},
		testReplyHook: func(msg string) {
			replies = append(replies, msg)
		},
	}

	b.command("stash set chest")
	b.command("stash auto on")
	if b.stashTarget == nil || *b.stashTarget != (protocol.BlockPos{5, 64, 5}) || !b.stashAuto {
		t.Fatalf("unexpected stash state: target=%v auto=%v", b.stashTarget, b.stashAuto)
	}

	b.mu.Lock()
	b.patrolActive = true
	b.patrolLoop = false
	b.patrolIndex = 1
	b.patrolNames = []string{"a", "b"}
	b.patrolTargets = []protocol.BlockPos{{10, 64, 10}, {20, 64, 20}}
	_, msg := b.advancePatrolLocked()
	b.mu.Lock()
	active := b.patrolActive
	b.mu.Unlock()
	if active || !strings.Contains(msg, "complete") {
		t.Fatalf("expected non-loop patrol to complete, active=%v msg=%q", active, msg)
	}
}

func TestStashKeepAndDepositFilters(t *testing.T) {
	var replies []string
	b := &Bot{
		fromConsole: true,
		itemNamesByID: map[int32]string{
			1: "minecraft:grass",
			2: "minecraft:diamond_pickaxe",
			3: "minecraft:iron_chestplate",
			4: "minecraft:cobblestone",
			5: "minecraft:stick",
		},
		testReplyHook: func(msg string) {
			replies = append(replies, msg)
		},
	}

	b.command("stash keep {minecraft:grass,item}")
	grass := protocol.ItemInstance{Stack: protocol.ItemStack{ItemType: protocol.ItemType{NetworkID: 1}, Count: 1}}
	stick := protocol.ItemInstance{Stack: protocol.ItemStack{ItemType: protocol.ItemType{NetworkID: 5}, Count: 1}}
	cobble := protocol.ItemInstance{Stack: protocol.ItemStack{ItemType: protocol.ItemType{NetworkID: 4}, Count: 1}}
	pick := protocol.ItemInstance{Stack: protocol.ItemStack{ItemType: protocol.ItemType{NetworkID: 2}, Count: 1}}

	b.mu.Lock()
	// grass matches minecraft:grass -> keep; stick is an item -> keep; cobble is a block -> deposit; pick is an item -> keep
	if !b.shouldSkipStashItemLocked(grass) || !b.shouldSkipStashItemLocked(stick) || !b.shouldSkipStashItemLocked(pick) {
		b.mu.Unlock()
		t.Fatalf("expected grass, stick, and pick to be kept by {minecraft:grass,item}")
	}
	if b.shouldSkipStashItemLocked(cobble) {
		b.mu.Unlock()
		t.Fatalf("expected cobblestone block to be deposited")
	}
	b.mu.Unlock()

	b.command("stash keep reset")
	b.command("stash deposit block")
	b.mu.Lock()
	// With deposit=block, only blocks (cobble, grass) should be deposited; stick (item) is skipped.
	if !b.shouldSkipStashItemLocked(stick) {
		b.mu.Unlock()
		t.Fatalf("expected stick to be skipped when deposit=[block]")
	}
	if b.shouldSkipStashItemLocked(cobble) {
		b.mu.Unlock()
		t.Fatalf("expected cobble to be deposited when deposit=[block]")
	}
	b.mu.Unlock()
}

func TestAutoToolAndDurabilityGuard(t *testing.T) {
	if preferredToolKind("minecraft:diamond_ore") != "pickaxe" {
		t.Fatalf("expected pickaxe for diamond_ore")
	}
	if preferredToolKind("minecraft:oak_log") != "axe" {
		t.Fatalf("expected axe for oak_log")
	}
	if preferredToolKind("minecraft:sand") != "shovel" {
		t.Fatalf("expected shovel for sand")
	}

	lowPick := protocol.ItemInstance{
		Stack: protocol.ItemStack{
			ItemType: protocol.ItemType{NetworkID: 1},
			Count:    1,
			NBTData:  map[string]any{"Damage": int32(1558)}, // 1561 - 1558 = 3 <= 5
		},
	}
	rem, _, hasDur := itemRemainingDurability("minecraft:diamond_pickaxe", lowPick)
	var defaultCfg config.Config
	if !hasDur || rem > defaultCfg.DurabilityGuardThreshold() {
		t.Fatalf("expected low durability warning (rem=%d <= %d)", rem, defaultCfg.DurabilityGuardThreshold())
	}
	defaultCfg.Behaviour.Rules.DurabilityGuardThreshold = 2
	if defaultCfg.DurabilityGuardThreshold() != 2 || rem <= defaultCfg.DurabilityGuardThreshold() {
		t.Fatalf("expected configurable threshold=2 to allow rem=%d", rem)
	}
}

func TestTriggersAndFindAndFormation(t *testing.T) {
	var replies []string
	reg := newLoadedBlockRegistry()
	reg.SetActualAirRID(0)
	reg.Register(1, "minecraft:chest")
	cache := NewChunkCache()
	cache.Enable(protocol.SubChunkPos{0, 4, 0})
	sub := cache.getOrCreateSubChunkLocked(protocol.SubChunkPos{0, 4, 0})
	sub.SetBlock(3, 0, 4, 1, 0) // (3, 64, 4)

	b := &Bot{
		botName:       "BotA",
		pos:           mgl32.Vec3{0.5, 64.0, 0.5},
		focusActive:   true,
		isFocused:     false, // unfocused!
		fromConsole:   true,
		blockRegistry: reg,
		chunkCache:    cache,
		players: map[string]player{
			"arie1906": {name: "Arie1906", online: true, hasLocation: true},
		},
		testReplyHook: func(msg string) {
			replies = append(replies, msg)
		},
	}

	// `all` bypasses focus
	b.command("all find chest 16")
	if !strings.Contains(replies[len(replies)-1], "chest @ <3, 64, 4>") {
		t.Fatalf("expected find to locate chest @ <3, 64, 4>, got %q", replies[len(replies)-1])
	}

	// `follow` formation offset
	b.command("all follow Arie1906 left 3")
	if b.followOffsetX != -3 || b.followOffsetZ != 0 {
		t.Fatalf("expected followOffset=(-3,0), got (%v,%v)", b.followOffsetX, b.followOffsetZ)
	}

	// `trigger` add/list/remove
	b.command("all trigger add interval 10 status")
	if len(b.triggers) != 1 || b.triggers[0].event != "interval" {
		t.Fatalf("expected 1 interval trigger, got %+v", b.triggers)
	}
	b.command("all trigger remove 1")
	if len(b.triggers) != 0 {
		t.Fatalf("expected trigger #1 removed, got %+v", b.triggers)
	}
}
