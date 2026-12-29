package bot

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"bebot/src/config"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// --- Auto-Tool & Durability Guard ---

func preferredToolKind(blockName string) string {
	b := strings.ToLower(strings.TrimPrefix(blockName, "minecraft:"))
	switch {
	case b == "", b == "air":
		return ""
	case strings.Contains(b, "leaves"), strings.Contains(b, "wool"), b == "web", b == "cobweb":
		return "shears"
	case strings.Contains(b, "dirt"), strings.Contains(b, "grass"), strings.Contains(b, "sand"),
		strings.Contains(b, "gravel"), strings.Contains(b, "clay"), strings.Contains(b, "snow"),
		strings.Contains(b, "mud"), b == "mycelium", b == "podzol", strings.Contains(b, "concrete_powder"),
		strings.Contains(b, "soul_soil"):
		return "shovel"
	case strings.Contains(b, "hay_block"), strings.Contains(b, "sculk"), strings.Contains(b, "sponge"),
		strings.Contains(b, "moss"), strings.Contains(b, "wart_block"), b == "target":
		return "hoe"
	case strings.Contains(b, "log"), strings.Contains(b, "wood"), strings.Contains(b, "plank"),
		strings.Contains(b, "stem"), strings.Contains(b, "hyphae"), strings.Contains(b, "chest"),
		strings.Contains(b, "barrel"), b == "crafting_table", b == "bookshelf",
		strings.Contains(b, "fence"), strings.Contains(b, "door"), strings.Contains(b, "trapdoor"),
		strings.Contains(b, "sign"), strings.Contains(b, "pumpkin"), strings.Contains(b, "melon"),
		strings.Contains(b, "oak_"), strings.Contains(b, "spruce_"), strings.Contains(b, "birch_"),
		strings.Contains(b, "jungle_"), strings.Contains(b, "acacia_"), strings.Contains(b, "mangrove_"),
		strings.Contains(b, "cherry_"), strings.Contains(b, "bamboo"),
		((strings.HasPrefix(b, "crimson_") || strings.HasPrefix(b, "warped_")) && !strings.Contains(b, "nylium")),
		b == "ladder", b == "lectern", b == "loom", b == "composter", b == "note_block",
		b == "jukebox", strings.Contains(b, "campfire"), b == "bee_nest", b == "beehive",
		b == "cartography_table", b == "fletching_table", b == "smithing_table",
		strings.Contains(b, "banner"), b == "scaffolding":
		return "axe"
	default:
		return "pickaxe"
	}
}

func toolTierScore(itemName string) int {
	n := strings.ToLower(itemName)
	switch {
	case strings.Contains(n, "netherite_"):
		return 6
	case strings.Contains(n, "diamond_"):
		return 5
	case strings.Contains(n, "iron_"):
		return 4
	case strings.Contains(n, "stone_"):
		return 3
	case strings.Contains(n, "golden_"):
		return 2
	case strings.Contains(n, "wooden_"):
		return 1
	case n == "minecraft:shears":
		return 4
	default:
		return 0
	}
}

func toolMaxDurability(itemName string) int {
	n := strings.ToLower(itemName)
	if n == "minecraft:shears" {
		return 238
	}
	isTool := false
	for _, s := range []string{"_pickaxe", "_shovel", "_axe", "_hoe", "_sword"} {
		if strings.HasSuffix(n, s) {
			isTool = true
			break
		}
	}
	if !isTool {
		return 0
	}
	switch {
	case strings.HasPrefix(n, "minecraft:netherite_"):
		return 2031
	case strings.HasPrefix(n, "minecraft:diamond_"):
		return 1561
	case strings.HasPrefix(n, "minecraft:iron_"):
		return 250
	case strings.HasPrefix(n, "minecraft:stone_"):
		return 131
	case strings.HasPrefix(n, "minecraft:golden_"):
		return 32
	case strings.HasPrefix(n, "minecraft:wooden_"):
		return 59
	default:
		return 0
	}
}

func itemRemainingDurability(itemName string, item protocol.ItemInstance) (remaining int, maxDur int, hasDur bool) {
	maxDur = toolMaxDurability(itemName)
	if maxDur <= 0 {
		return 0, 0, false
	}
	dmg := 0
	if item.Stack.NBTData != nil {
		if raw, ok := item.Stack.NBTData["Damage"]; ok {
			switch v := raw.(type) {
			case int32:
				dmg = int(v)
			case int16:
				dmg = int(v)
			case int64:
				dmg = int(v)
			case int:
				dmg = v
			}
		}
	}
	return maxDur - dmg, maxDur, true
}

func matchesToolKind(itemName, kind string) bool {
	n := strings.ToLower(itemName)
	if kind == "shears" {
		return n == "minecraft:shears"
	}
	return strings.HasSuffix(n, "_"+kind)
}

func (b *Bot) ensureBestToolForBlock(pos protocol.BlockPos) {
	b.mu.Lock()
	wantAutoTool := config.RuleAutoToolOn(b.cfg)
	wantGuard := config.RuleDurabilityGuardOn(b.cfg)
	guardThreshold := b.cfg.DurabilityGuardThreshold()
	if (!wantAutoTool && !wantGuard) || b.conn == nil || b.gameMode == 1 {
		b.mu.Unlock()
		return
	}
	var rid uint32
	var found bool
	if b.blockRuntimeIDs != nil {
		rid, found = b.blockRuntimeIDs[pos]
	}
	if !found && b.chunkCache != nil && b.chunkCache.IsEnabled() {
		rid, found = b.chunkCache.BlockAt(pos)
	}
	blockName := ""
	if found && b.blockRegistry != nil {
		blockName, _ = b.blockRegistry.ResolveName(rid)
	}
	wantKind := preferredToolKind(blockName)
	if !found && wantAutoTool {
		// Block not yet in chunkCache/blockRuntimeIDs: default to pickaxe rather than bare hand.
		wantKind = "pickaxe"
	}
	if wantAutoTool && wantKind == "" {
		b.mu.Unlock()
		return
	}

	bestSlot := -1
	bestScore := -1
	emptyHotbar := -1
	safeNonToolHotbar := -1
	for i, item := range b.inventory {
		if i >= 36 {
			break
		}
		if item.Stack.Count == 0 {
			if i < 9 && emptyHotbar == -1 {
				emptyHotbar = i
			}
			if i < 9 && safeNonToolHotbar == -1 {
				safeNonToolHotbar = i
			}
			continue
		}
		name := b.itemNamesByID[item.Stack.ItemType.NetworkID]
		rem, _, hasDur := itemRemainingDurability(name, item)
		if !hasDur && i < 9 && safeNonToolHotbar == -1 {
			safeNonToolHotbar = i
		}
		if wantGuard && hasDur && rem <= guardThreshold {
			continue
		}
		if !wantAutoTool || !matchesToolKind(name, wantKind) {
			continue
		}
		score := toolTierScore(name) * 10
		if i < 9 {
			score++
		}
		if score > bestScore {
			bestScore = score
			bestSlot = i
		}
	}

	heldName := b.itemNamesByID[b.heldItem.Stack.ItemType.NetworkID]
	heldRem, _, heldHasDur := itemRemainingDurability(heldName, b.heldItem)
	curHotbar := int(b.hotbarSlot)
	c := b.conn
	b.mu.Unlock()

	if wantAutoTool && bestSlot >= 0 {
		if bestSlot == curHotbar {
			return
		}
		targetSlot := bestSlot
		if bestSlot >= 9 {
			dst := emptyHotbar
			if dst < 0 {
				dst = 8
			}
			if !b.swapOrMoveSlot(c, bestSlot, dst) {
				return
			}
			targetSlot = dst
		}
		b.selectHotbarQuiet(byte(targetSlot))
		return
	}

	if wantGuard && heldHasDur && heldRem <= guardThreshold && safeNonToolHotbar >= 0 && safeNonToolHotbar != curHotbar {
		b.selectHotbarQuiet(byte(safeNonToolHotbar))
	}
}

// --- Block Scanner (`find`) ---

type foundBlock struct {
	pos  protocol.BlockPos
	name string
	dist float64
}

// findCmd handles: find <block_name> [radius] [goto]
func (b *Bot) findCmd(args []string) {
	if len(args) == 0 {
		b.reply("Usage: find <block_name> [radius] [goto]")
		return
	}
	query := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(args[0]), "minecraft:"))
	radius := 32
	autoGoto := false
	for _, a := range args[1:] {
		if strings.EqualFold(a, "goto") {
			autoGoto = true
			continue
		}
		if r, err := strconv.Atoi(a); err == nil && r > 0 {
			radius = r
		}
	}
	if radius > 96 {
		radius = 96
	}

	b.mu.Lock()
	reg := b.blockRegistry
	cc := b.chunkCache
	pos := b.pos
	b.mu.Unlock()

	if reg == nil || !reg.IsLoaded() {
		b.reply("[Find] Block palette not loaded. Run 'palette load' first.")
		return
	}
	if cc == nil || !cc.IsEnabled() {
		b.reply("[Find] Chunk cache not loaded. Run 'chunk load' first.")
		return
	}

	cx := int32(math.Floor(float64(pos.X())))
	cy := int32(math.Floor(float64(pos.Y())))
	cz := int32(math.Floor(float64(pos.Z())))
	r32 := int32(radius)

	b.mu.Lock()
	airRIDs := make(map[uint32]bool, len(b.mineAirRuntimeIDs))
	for id, v := range b.mineAirRuntimeIDs {
		airRIDs[id] = v
	}
	b.mu.Unlock()

	var matches []foundBlock
	for x := cx - r32; x <= cx+r32; x++ {
		for y := cy - r32; y <= cy+r32; y++ {
			for z := cz - r32; z <= cz+r32; z++ {
				bp := protocol.BlockPos{x, y, z}
				rid, ok := cc.BlockAt(bp)
				if !ok || rid == 0 || airRIDs[rid] {
					continue
				}
				name, ok := reg.ResolveName(rid)
				if !ok {
					continue
				}
				clean := strings.ToLower(strings.TrimPrefix(name, "minecraft:"))
				if strings.Contains(clean, query) {
					dx := float64(x) - float64(pos.X())
					dy := float64(y) - float64(pos.Y())
					dz := float64(z) - float64(pos.Z())
					matches = append(matches, foundBlock{
						pos:  bp,
						name: clean,
						dist: math.Sqrt(dx*dx + dy*dy + dz*dz),
					})
				}
			}
		}
	}

	if len(matches) == 0 {
		b.reply(fmt.Sprintf("[Find] No %q found within %dm of loaded chunks.", query, radius))
		return
	}
	sort.Slice(matches, func(i, j int) bool {
		return matches[i].dist < matches[j].dist
	})
	limit := 5
	if len(matches) < limit {
		limit = len(matches)
	}
	var parts []string
	for i := 0; i < limit; i++ {
		m := matches[i]
		parts = append(parts, fmt.Sprintf("%s @ <%d, %d, %d> (%.1fm)", m.name, m.pos.X(), m.pos.Y(), m.pos.Z(), m.dist))
	}
	b.reply(fmt.Sprintf("[Find] %d match(es): %s", len(matches), strings.Join(parts, " | ")))
	if autoGoto {
		b.StartPath(matches[0].pos, "")
	}
}
