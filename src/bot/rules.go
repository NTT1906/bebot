package bot

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"bebot/src/config"
	"bebot/src/waypoint"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

type ruleSpec struct {
	name    string
	cfgKey  string
	ptr     func(*config.RulesConfig) **bool
	enabled func(config.Config) bool
}

var ruleSpecs = []ruleSpec{
	{
		name:    "auto-eat",
		cfgKey:  "behaviour.rules.auto_eat",
		ptr:     func(r *config.RulesConfig) **bool { return &r.AutoEat },
		enabled: config.RuleAutoEatOn,
	},
	{
		name:    "auto-respawn",
		cfgKey:  "behaviour.rules.auto_respawn",
		ptr:     func(r *config.RulesConfig) **bool { return &r.AutoRespawn },
		enabled: config.RuleAutoRespawnOn,
	},
	{
		name:    "auto-death-back",
		cfgKey:  "behaviour.rules.auto_death_back",
		ptr:     func(r *config.RulesConfig) **bool { return &r.AutoDeathBack },
		enabled: config.RuleAutoDeathBackOn,
	},
	{
		name:    "auto-totem",
		cfgKey:  "behaviour.rules.auto_totem",
		ptr:     func(r *config.RulesConfig) **bool { return &r.AutoTotem },
		enabled: config.RuleAutoTotemOn,
	},
	{
		name:    "auto-armor",
		cfgKey:  "behaviour.rules.auto_armor",
		ptr:     func(r *config.RulesConfig) **bool { return &r.AutoArmor },
		enabled: config.RuleAutoArmorOn,
	},
	{
		name:    "auto-doors",
		cfgKey:  "behaviour.rules.auto_doors",
		ptr:     func(r *config.RulesConfig) **bool { return &r.AutoDoors },
		enabled: config.RuleAutoDoorsOn,
	},
	{
		name:    "auto-scaffold",
		cfgKey:  "behaviour.rules.auto_scaffold",
		ptr:     func(r *config.RulesConfig) **bool { return &r.AutoScaffold },
		enabled: config.RuleAutoScaffoldOn,
	},
	{
		name:    "auto-tool",
		cfgKey:  "behaviour.rules.auto_tool",
		ptr:     func(r *config.RulesConfig) **bool { return &r.AutoTool },
		enabled: config.RuleAutoToolOn,
	},
	{
		name:    "durability-guard",
		cfgKey:  "behaviour.rules.durability_guard",
		ptr:     func(r *config.RulesConfig) **bool { return &r.DurabilityGuard },
		enabled: config.RuleDurabilityGuardOn,
	},
}

func normalizeRuleName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "behaviour.rules.")
	s = strings.ReplaceAll(s, "_", "-")
	return s
}

func lookupRuleSpec(name string) (ruleSpec, bool) {
	norm := normalizeRuleName(name)
	for _, spec := range ruleSpecs {
		if spec.name == norm {
			return spec, true
		}
	}
	return ruleSpec{}, false
}

// ruleCmd handles: rule [list | get <name> | set <name> <true|false|on|off|~>]
func (b *Bot) ruleCmd(args []string) {
	if len(args) == 0 || strings.EqualFold(args[0], "list") {
		b.mu.Lock()
		cur := b.cfg
		saved := b.savedCfg
		b.mu.Unlock()

		var lines []string
		for _, spec := range ruleSpecs {
			p := *spec.ptr(&cur.Behaviour.Rules)
			sp := *spec.ptr(&saved.Behaviour.Rules)
			valStr := "<default: false>"
			if p != nil {
				valStr = strconv.FormatBool(*p)
			}
			dirty := ""
			if (p == nil) != (sp == nil) || (p != nil && sp != nil && *p != *sp) {
				dirty = " *"
			}
			lines = append(lines, fmt.Sprintf("%s = %s%s", spec.name, valStr, dirty))
		}
		b.reply("[Rules] " + strings.Join(lines, " | "))
		return
	}

	sub := strings.ToLower(args[0])
	switch sub {
	case "get":
		if len(args) < 2 {
			b.reply("Usage: rule get <name>")
			return
		}
		b.replySingleRule(args[1])
	case "set":
		if len(args) < 3 {
			b.reply("Usage: rule set <name> <true|false|~>")
			return
		}
		b.setRuleValue(args[1], args[2])
	default:
		if len(args) == 1 {
			b.replySingleRule(args[0])
			return
		}
		b.setRuleValue(args[0], args[1])
	}
}

func (b *Bot) replySingleRule(name string) {
	spec, ok := lookupRuleSpec(name)
	if !ok {
		b.reply(fmt.Sprintf("[Rules] unknown rule %q (available: auto-eat, auto-respawn, auto-death-back, auto-totem, auto-armor, auto-doors, auto-scaffold, auto-tool, durability-guard)", name))
		return
	}
	b.mu.Lock()
	p := *spec.ptr(&b.cfg.Behaviour.Rules)
	sp := *spec.ptr(&b.savedCfg.Behaviour.Rules)
	b.mu.Unlock()

	valStr := "<default: false>"
	if p != nil {
		valStr = strconv.FormatBool(*p)
	}
	dirty := ""
	if (p == nil) != (sp == nil) || (p != nil && sp != nil && *p != *sp) {
		dirty = " *"
	}
	b.reply(fmt.Sprintf("[Rules] %s = %s%s", spec.name, valStr, dirty))
}

func parseRuleBool(raw string) (*bool, error) {
	if config.IsDefaultKeyword(raw) {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "on", "1", "yes":
		v := true
		return &v, nil
	case "false", "off", "0", "no":
		v := false
		return &v, nil
	default:
		return nil, fmt.Errorf("expected true/false/on/off/~, got %q", raw)
	}
}

func (b *Bot) setRuleValue(name, rawVal string) {
	spec, ok := lookupRuleSpec(name)
	if !ok {
		b.reply(fmt.Sprintf("[Rules] unknown rule %q (available: auto-eat, auto-respawn, auto-death-back, auto-totem, auto-armor, auto-doors, auto-scaffold, auto-tool, durability-guard)", name))
		return
	}
	parsed, err := parseRuleBool(rawVal)
	if err != nil {
		b.reply(fmt.Sprintf("[Rules] invalid value for %s: %v", spec.name, err))
		return
	}

	b.mu.Lock()
	*spec.ptr(&b.cfg.Behaviour.Rules) = parsed
	cfgCopy := b.cfg
	saved := b.savedCfg
	b.mu.Unlock()

	valStr := "<default: false>"
	if parsed != nil {
		valStr = strconv.FormatBool(*parsed)
	}
	sp := *spec.ptr(&saved.Behaviour.Rules)
	dirty := ""
	if (parsed == nil) != (sp == nil) || (parsed != nil && sp != nil && *parsed != *sp) {
		dirty = " *"
	}
	b.reply(fmt.Sprintf("[Rules] %s = %s%s", spec.name, valStr, dirty))

	if spec.enabled(cfgCopy) {
		switch spec.name {
		case "auto-eat":
			go b.checkAutoEat()
		case "auto-totem", "auto-armor":
			go b.checkAutoTotemAndArmor()
		}
	}
}

// --- Auto-Eat ---

var foodPriority = map[string]int{
	"minecraft:golden_carrot":          100,
	"minecraft:cooked_beef":            95,
	"minecraft:cooked_porkchop":        95,
	"minecraft:cooked_mutton":          90,
	"minecraft:cooked_salmon":          88,
	"minecraft:golden_apple":           85,
	"minecraft:enchanted_golden_apple": 84,
	"minecraft:baked_potato":           80,
	"minecraft:bread":                  80,
	"minecraft:cooked_chicken":         78,
	"minecraft:cooked_rabbit":          75,
	"minecraft:cooked_cod":             72,
	"minecraft:pumpkin_pie":            70,
	"minecraft:rabbit_stew":            68,
	"minecraft:mushroom_stew":          65,
	"minecraft:beetroot_soup":          65,
	"minecraft:carrot":                 55,
	"minecraft:apple":                  52,
	"minecraft:melon_slice":            45,
	"minecraft:sweet_berries":          42,
	"minecraft:glow_berries":           42,
	"minecraft:cookie":                 40,
	"minecraft:honey_bottle":           40,
	"minecraft:dried_kelp":             35,
	"minecraft:potato":                 30,
	"minecraft:beetroot":               30,
	"minecraft:beef":                   20,
	"minecraft:porkchop":               20,
	"minecraft:mutton":                 20,
	"minecraft:chicken":                15,
	"minecraft:rabbit":                 15,
	"minecraft:cod":                    15,
	"minecraft:salmon":                 15,
	"minecraft:tropical_fish":          10,
	"minecraft:rotten_flesh":           5,
}

func (b *Bot) checkAutoEat() {
	b.mu.Lock()
	if !config.RuleAutoEatOn(b.cfg) || b.conn == nil || b.eating || b.isDead || b.gameMode == 1 {
		b.mu.Unlock()
		return
	}
	if !b.hungerKnown || b.hunger >= 18.0 || b.autoEatCooldownTicks > 0 {
		b.mu.Unlock()
		return
	}
	bestSlot := -1
	bestScore := -1
	emptyHotbar := -1
	for i, item := range b.inventory {
		if i >= 36 {
			break
		}
		if item.Stack.Count == 0 {
			if i < 9 && emptyHotbar == -1 {
				emptyHotbar = i
			}
			continue
		}
		name := b.itemNamesByID[item.Stack.ItemType.NetworkID]
		score, ok := foodPriority[name]
		if !ok {
			continue
		}
		// Prefer food already in hotbar on ties
		if i < 9 {
			score++
		}
		if score > bestScore {
			bestScore = score
			bestSlot = i
		}
	}
	c := b.conn
	b.mu.Unlock()

	if bestSlot < 0 {
		return
	}

	targetHotbar := bestSlot
	if bestSlot >= 9 {
		dst := emptyHotbar
		if dst < 0 {
			dst = 8
		}
		if !b.swapOrMoveSlot(c, bestSlot, dst) {
			return
		}
		targetHotbar = dst
	}

	b.selectHotbarQuiet(byte(targetHotbar))

	b.mu.Lock()
	if b.eating || b.conn == nil || b.isDead {
		b.mu.Unlock()
		return
	}
	slot := b.hotbarSlot
	held := b.heldItem
	eyePos := b.pos
	b.eating = true
	b.eatTicks = 0
	b.eatMaxTicks = defaultEatMaxTicks
	b.autoEatCooldownTicks = 45
	txData := protocol.UseItemTransactionData{
		ActionType:      protocol.UseItemActionClickAir,
		TriggerType:     protocol.TriggerTypePlayerInput,
		BlockPosition:   protocol.BlockPos{},
		BlockFace:       255,
		HotBarSlot:      int32(slot),
		HeldItem:        held,
		Position:        eyePos,
		ClickedPosition: mgl32.Vec3{},
		BlockRuntimeID:  0,
	}
	b.placePending = &txData
	b.mu.Unlock()
}

// --- Auto-Respawn & Death Waypoint ---

func (b *Bot) recordDeathWaypointLocked() mgl32.Vec3 {
	pos := b.pos
	if b.deathSavedForRespawn {
		return pos
	}
	b.deathSavedForRespawn = true
	if b.waypoints == nil {
		b.waypoints = make(map[string]waypoint.Waypoint)
	}
	b.waypoints["death"] = waypoint.Waypoint{
		X:    pos.X(),
		Y:    pos.Y(),
		Z:    pos.Z(),
		Note: "last death",
	}
	return pos
}

func (b *Bot) saveDeathWaypoint() {
	b.mu.Lock()
	already := b.deathSavedForRespawn
	pos := b.recordDeathWaypointLocked()
	b.mu.Unlock()
	if !already {
		b.saveWaypoints()
		log.Printf("bebot: death at (%.1f, %.1f, %.1f) saved to waypoint 'death'\n", pos.X(), pos.Y(), pos.Z())
	}
}

func (b *Bot) manualRespawnCmd() {
	b.mu.Lock()
	c := b.conn
	entityID := b.entityID
	pos := b.pos
	b.mu.Unlock()
	if c == nil {
		b.reply("Not connected.")
		return
	}
	if err := c.WritePacket(&packet.Respawn{
		Position:        pos,
		State:           packet.RespawnStateClientReadyToSpawn,
		EntityRuntimeID: entityID,
	}); err != nil {
		b.reply(fmt.Sprintf("Respawn packet failed: %v", err))
		return
	}
	if err := c.WritePacket(&packet.PlayerAction{
		EntityRuntimeID: entityID,
		ActionType:      protocol.PlayerActionRespawn,
		BlockFace:       -1,
	}); err != nil {
		b.reply(fmt.Sprintf("Respawn action failed: %v", err))
		return
	}
	_ = c.Flush()
	b.reply("[Bebot] Sent respawn request.")
}

// --- Auto-Totem & Auto-Armor ---

func armorSlotAndTier(name string) (slot int, tier int, ok bool) {
	switch {
	case strings.HasSuffix(name, "_helmet"):
		slot = 0
	case strings.HasSuffix(name, "_chestplate"):
		slot = 1
	case strings.HasSuffix(name, "_leggings"):
		slot = 2
	case strings.HasSuffix(name, "_boots"):
		slot = 3
	default:
		return 0, 0, false
	}
	switch {
	case strings.HasPrefix(name, "minecraft:netherite_"):
		tier = 6
	case strings.HasPrefix(name, "minecraft:diamond_"):
		tier = 5
	case strings.HasPrefix(name, "minecraft:turtle_"):
		tier = 4
	case strings.HasPrefix(name, "minecraft:iron_"):
		tier = 3
	case strings.HasPrefix(name, "minecraft:chainmail_"):
		tier = 2
	case strings.HasPrefix(name, "minecraft:golden_"):
		tier = 1
	case strings.HasPrefix(name, "minecraft:leather_"):
		tier = 0
	default:
		return 0, 0, false
	}
	return slot, tier, true
}

func (b *Bot) checkAutoTotemAndArmor() {
	b.mu.Lock()
	if b.conn == nil || b.isDead {
		b.mu.Unlock()
		return
	}
	if b.autoEquipRunning {
		b.autoEquipPending = true
		b.mu.Unlock()
		return
	}
	wantTotem := config.RuleAutoTotemOn(b.cfg)
	wantArmor := config.RuleAutoArmorOn(b.cfg)
	if !wantTotem && !wantArmor {
		b.mu.Unlock()
		return
	}
	b.autoEquipRunning = true
	b.autoEquipPending = false
	c := b.conn
	b.mu.Unlock()

	defer func() {
		b.mu.Lock()
		b.autoEquipRunning = false
		b.autoEquipPending = false
		b.mu.Unlock()
	}()

	for {
		if wantTotem {
			b.equipBestTotem(c)
		}
		if wantArmor {
			b.equipBestArmor(c)
		}

		b.mu.Lock()
		if !b.autoEquipPending || b.conn != c || b.isDead {
			b.autoEquipPending = false
			b.mu.Unlock()
			break
		}
		b.autoEquipPending = false
		wantTotem = config.RuleAutoTotemOn(b.cfg)
		wantArmor = config.RuleAutoArmorOn(b.cfg)
		b.mu.Unlock()
	}
}

func (b *Bot) equipItemStackOn() bool {
	b.mu.Lock()
	mode := config.EquipItemMode(b.cfg)
	b.mu.Unlock()
	return mode != "legacy"
}

func (b *Bot) equipBestTotem(c *minecraft.Conn) {
	b.mu.Lock()
	offhand := b.offhand
	offhandName := ""
	if offhand.Stack.Count > 0 {
		offhandName = b.itemNamesByID[offhand.Stack.ItemType.NetworkID]
	}
	if offhandName == "minecraft:totem_of_undying" {
		b.mu.Unlock()
		return
	}
	totemSlot := -1
	var totemItem protocol.ItemInstance
	for i, item := range b.inventory {
		if i >= 36 || item.Stack.Count == 0 {
			continue
		}
		if b.itemNamesByID[item.Stack.ItemType.NetworkID] == "minecraft:totem_of_undying" {
			totemSlot = i
			totemItem = item
			break
		}
	}
	b.mu.Unlock()

	if totemSlot < 0 {
		return
	}
	equipped := false
	if b.equipItemStackOn() {
		equipped = b.moveInventoryToEquip(c, totemSlot, totemItem, protocol.ContainerOffhand, 1, offhand) ||
			b.moveInventoryToEquip(c, totemSlot, totemItem, protocol.ContainerOffhand, 0, offhand)
	}
	if !equipped {
		tx := &packet.InventoryTransaction{
			Actions: []protocol.InventoryAction{
				{
					SourceType:    protocol.InventoryActionSourceContainer,
					WindowID:      protocol.Option(int8(protocol.WindowIDInventory)),
					InventorySlot: uint32(totemSlot),
					OldItem:       totemItem,
					NewItem:       offhand,
				},
				{
					SourceType:    protocol.InventoryActionSourceContainer,
					WindowID:      protocol.Option(int8(protocol.WindowIDOffHand)),
					InventorySlot: 0,
					OldItem:       offhand,
					NewItem:       totemItem,
				},
			},
			TransactionData: &protocol.NormalTransactionData{},
		}
		if err := c.WritePacket(tx); err == nil {
			_ = c.Flush()
			equipped = true
		}
	}
	if equipped {
		b.mu.Lock()
		b.inventory[totemSlot] = offhand
		b.offhand = totemItem
		if byte(totemSlot) == b.hotbarSlot {
			b.heldItem = offhand
		}
		b.mu.Unlock()
		log.Printf("bebot: auto-totem equipped totem from slot %d\n", totemSlot)
	}
}

func (b *Bot) equipBestArmor(c *minecraft.Conn) {
	for armorSlot := 0; armorSlot < 4; armorSlot++ {
		b.mu.Lock()
		curArmor := b.armor[armorSlot]
		curTier := -1
		if curArmor.Stack.Count > 0 {
			if s, tier, ok := armorSlotAndTier(b.itemNamesByID[curArmor.Stack.ItemType.NetworkID]); ok && s == armorSlot {
				curTier = tier
			}
		}
		bestSlot := -1
		bestTier := curTier
		var bestItem protocol.ItemInstance
		for i, item := range b.inventory {
			if i >= 36 || item.Stack.Count == 0 {
				continue
			}
			s, tier, ok := armorSlotAndTier(b.itemNamesByID[item.Stack.ItemType.NetworkID])
			if ok && s == armorSlot && tier > bestTier {
				bestTier = tier
				bestSlot = i
				bestItem = item
			}
		}
		b.mu.Unlock()

		if bestSlot < 0 {
			continue
		}
		if b.equipItemStackOn() && b.moveInventoryToEquip(c, bestSlot, bestItem, protocol.ContainerArmor, byte(armorSlot), curArmor) {
			b.mu.Lock()
			b.inventory[bestSlot] = curArmor
			b.armor[armorSlot] = bestItem
			if byte(bestSlot) == b.hotbarSlot {
				b.heldItem = curArmor
			}
			b.mu.Unlock()
			log.Printf("bebot: auto-armor equipped slot %d from inv %d\n", armorSlot, bestSlot)
			continue
		}
		// Fallback if server rejects direct ContainerArmor ItemStackRequest:
		// move to hotbar if needed and right-click air to equip natively.
		targetHotbar := bestSlot
		if bestSlot >= 9 {
			if !b.swapOrMoveSlot(c, bestSlot, 8) {
				continue
			}
			targetHotbar = 8
		}
		b.selectHotbarQuiet(byte(targetHotbar))
		time.Sleep(25 * time.Millisecond)
		b.useItemInHand()
		b.mu.Lock()
		b.armor[armorSlot] = bestItem
		b.mu.Unlock()
		log.Printf("bebot: auto-armor equipped slot %d via hotbar %d\n", armorSlot, targetHotbar)
	}
}

func (b *Bot) moveInventoryToEquip(c *minecraft.Conn, invSlot int, invItem protocol.ItemInstance, dstContainer byte, dstSlot byte, dstItem protocol.ItemInstance) bool {
	if invItem.StackNetworkID == 0 {
		return false
	}
	srcContainer, srcSlotID, ok := playerSlotContainer(invSlot)
	if !ok {
		return false
	}

	return b.withOpenInventory(c, func() bool {
		srcInfo := stackReqSlotInfo(srcContainer, srcSlotID, invItem.StackNetworkID)
		var action protocol.StackRequestAction
		if dstItem.Stack.Count == 0 {
			place := &protocol.PlaceStackRequestAction{}
			place.Count = 1
			place.Source = srcInfo
			place.Destination = stackReqSlotInfo(dstContainer, dstSlot, 0)
			action = place
		} else {
			action = &protocol.SwapStackRequestAction{
				Source:      srcInfo,
				Destination: stackReqSlotInfo(dstContainer, dstSlot, dstItem.StackNetworkID),
			}
		}
		ok, _ := b.sendItemStackRequest(c, []protocol.StackRequestAction{action})
		return ok
	})
}
