package bot

import (
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// --- Patrol Routes ---

// patrolCmd handles: patrol <wp1> <wp2> ... [loop] | patrol stop | patrol status
func (b *Bot) patrolCmd(args []string) {
	if len(args) == 0 || strings.EqualFold(args[0], "status") {
		b.mu.Lock()
		active := b.patrolActive
		loop := b.patrolLoop
		idx := b.patrolIndex
		names := append([]string(nil), b.patrolNames...)
		b.mu.Unlock()
		if !active {
			b.reply("[Patrol] Inactive. Usage: patrol <wp1> <wp2> ... [loop]")
			return
		}
		b.reply(fmt.Sprintf("[Patrol] Active (%d/%d: %s, loop=%v).", idx+1, len(names), strings.Join(names, " -> "), loop))
		return
	}

	if strings.EqualFold(args[0], "stop") || strings.EqualFold(args[0], "off") {
		b.mu.Lock()
		was := b.patrolActive
		b.patrolActive = false
		b.patrolTargets = nil
		b.patrolNames = nil
		b.patrolIndex = 0
		b.mu.Unlock()
		b.stopPath()
		if was {
			b.reply("[Patrol] Stopped.")
		} else {
			b.reply("[Patrol] Not active.")
		}
		return
	}

	loop := false
	rawNames := args
	if len(rawNames) > 1 && strings.EqualFold(rawNames[len(rawNames)-1], "loop") {
		loop = true
		rawNames = rawNames[:len(rawNames)-1]
	}
	if len(rawNames) == 0 {
		b.reply("Usage: patrol <wp1> <wp2> ... [loop]")
		return
	}

	targets := make([]protocol.BlockPos, 0, len(rawNames))
	resolvedNames := make([]string, 0, len(rawNames))
	for _, raw := range rawNames {
		canon, wp, ok := b.waypointLookup(raw)
		if !ok {
			b.reply(fmt.Sprintf("[Patrol] Unknown waypoint %q.", raw))
			return
		}
		targets = append(targets, protocol.BlockPos{
			int32(math.Floor(float64(wp.X))),
			int32(math.Floor(float64(wp.Y))),
			int32(math.Floor(float64(wp.Z))),
		})
		resolvedNames = append(resolvedNames, canon)
	}

	b.mu.Lock()
	b.patrolActive = true
	b.patrolLoop = loop
	b.patrolIndex = 0
	b.patrolNames = resolvedNames
	b.patrolTargets = targets
	b.mu.Unlock()

	b.reply(fmt.Sprintf("[Patrol] Starting route (%s, loop=%v).", strings.Join(resolvedNames, " -> "), loop))
	b.StartPath(targets[0], "")
}

func (b *Bot) stopPatrolLocked() {
	b.patrolActive = false
	b.patrolTargets = nil
	b.patrolNames = nil
	b.patrolIndex = 0
}

// advancePatrolLocked advances to the next patrol waypoint when the current one
// is reached. Caller must hold b.mu; releases b.mu before returning.
func (b *Bot) advancePatrolLocked() (bool, string) {
	if !b.patrolActive || len(b.patrolTargets) == 0 {
		b.mu.Unlock()
		return false, ""
	}
	nextIdx := b.patrolIndex + 1
	if nextIdx >= len(b.patrolTargets) {
		if !b.patrolLoop {
			b.stopPatrolLocked()
			b.mu.Unlock()
			return false, "[Patrol] Route complete!"
		}
		nextIdx = 0
	}
	b.patrolIndex = nextIdx
	nextTarget := b.patrolTargets[nextIdx]
	nextName := b.patrolNames[nextIdx]
	b.mu.Unlock()

	go func() {
		time.Sleep(150 * time.Millisecond)
		b.StartPath(nextTarget, "")
	}()
	return false, fmt.Sprintf("[Patrol] Reached waypoint; heading to %q <%d, %d, %d>...",
		nextName, nextTarget.X(), nextTarget.Y(), nextTarget.Z())
}

// --- Chest Deposit / Stash ---

// stashCmd handles: stash <x y z | waypoint> | stash set <x y z | waypoint> | stash auto [on|off] | stash clear | stash status
func (b *Bot) stashCmd(args []string) {
	if len(args) == 0 || strings.EqualFold(args[0], "status") {
		b.mu.Lock()
		t := b.stashTarget
		auto := b.stashAuto
		running := b.stashRunning
		keep := b.effectiveStashKeepLocked()
		dep := append([]string(nil), b.stashDeposit...)
		b.mu.Unlock()
		targetStr := "unset"
		if t != nil {
			targetStr = fmt.Sprintf("<%d, %d, %d>", t.X(), t.Y(), t.Z())
		}
		depStr := "all"
		if len(dep) > 0 {
			depStr = strings.Join(dep, ",")
		}
		b.reply(fmt.Sprintf("[Stash] target=%s | auto=%v | active=%v | keep=[%s] | deposit=[%s]",
			targetStr, auto, running, strings.Join(keep, ","), depStr))
		return
	}

	sub := strings.ToLower(args[0])
	switch sub {
	case "keep", "deposit":
		b.handleStashFilterCmd(sub, args[1:])
		return
	case "clear":
		b.mu.Lock()
		b.stashTarget = nil
		b.stashAuto = false
		b.mu.Unlock()
		b.reply("[Stash] Cleared target and disabled auto-stash.")
		return
	case "auto":
		b.mu.Lock()
		if len(args) < 2 {
			b.stashAuto = !b.stashAuto
		} else {
			switch strings.ToLower(args[1]) {
			case "on", "true", "1":
				b.stashAuto = true
			case "off", "false", "0":
				b.stashAuto = false
			default:
				b.mu.Unlock()
				b.reply("Usage: stash auto [on|off]")
				return
			}
		}
		auto := b.stashAuto
		hasTarget := b.stashTarget != nil
		b.mu.Unlock()
		if auto && !hasTarget {
			b.reply("[Stash] Auto-stash enabled (note: set a chest first with 'stash set <x y z|waypoint>').")
		} else {
			b.reply(fmt.Sprintf("[Stash] Auto-stash = %v.", auto))
		}
		return
	case "set":
		pos, ok := b.parseStashTarget(args[1:])
		if !ok {
			b.reply("Usage: stash set <x y z | waypoint>")
			return
		}
		b.mu.Lock()
		b.stashTarget = &pos
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[Stash] Chest target set to <%d, %d, %d>.", pos.X(), pos.Y(), pos.Z()))
		return
	}

	pos, ok := b.parseStashTarget(args)
	if !ok {
		b.reply("Usage: stash <x y z | waypoint> | stash set <x y z | waypoint> | stash auto [on|off]")
		return
	}
	b.mu.Lock()
	b.stashTarget = &pos
	b.mu.Unlock()
	go b.runStashDeposit(pos, false, nil)
}

func (b *Bot) parseStashTarget(args []string) (protocol.BlockPos, bool) {
	if len(args) == 1 {
		if _, wp, ok := b.waypointLookup(args[0]); ok {
			return protocol.BlockPos{
				int32(math.Floor(float64(wp.X))),
				int32(math.Floor(float64(wp.Y))),
				int32(math.Floor(float64(wp.Z))),
			}, true
		}
		return protocol.BlockPos{}, false
	}
	if len(args) >= 3 {
		x, err1 := strconv.Atoi(args[0])
		y, err2 := strconv.Atoi(args[1])
		z, err3 := strconv.Atoi(args[2])
		if err1 == nil && err2 == nil && err3 == nil {
			return protocol.BlockPos{int32(x), int32(y), int32(z)}, true
		}
	}
	return protocol.BlockPos{}, false
}

func (b *Bot) isInventoryFullLocked() bool {
	if len(b.inventory) < 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		if b.inventory[i].Stack.Count == 0 {
			return false
		}
	}
	return true
}

var defaultStashKeep = []string{"tool", "armor", "food", "totem", "shield"}

func (b *Bot) effectiveStashKeepLocked() []string {
	if b.stashKeep == nil {
		return append([]string(nil), defaultStashKeep...)
	}
	return append([]string(nil), b.stashKeep...)
}

func parseStashFilterTokens(args []string) []string {
	joined := strings.Join(args, " ")
	joined = strings.TrimSpace(joined)
	joined = strings.TrimPrefix(joined, "{")
	joined = strings.TrimSuffix(joined, "}")
	joined = strings.ReplaceAll(joined, ",", " ")
	fields := strings.Fields(joined)
	out := make([]string, 0, len(fields))
	seen := make(map[string]bool, len(fields))
	for _, f := range fields {
		tok := strings.ToLower(strings.TrimSpace(f))
		if tok != "" && !seen[tok] {
			seen[tok] = true
			out = append(out, tok)
		}
	}
	return out
}

func (b *Bot) handleStashFilterCmd(kind string, args []string) {
	isKeep := kind == "keep"
	if len(args) == 0 || strings.EqualFold(args[0], "list") {
		b.mu.Lock()
		var cur []string
		if isKeep {
			cur = b.effectiveStashKeepLocked()
		} else {
			cur = append([]string(nil), b.stashDeposit...)
		}
		b.mu.Unlock()
		if len(cur) == 0 {
			b.reply(fmt.Sprintf("[Stash] %s list is empty.", kind))
		} else {
			b.reply(fmt.Sprintf("[Stash] %s = [%s]", kind, strings.Join(cur, ", ")))
		}
		return
	}

	action := strings.ToLower(args[0])
	switch action {
	case "reset", "default":
		b.mu.Lock()
		if isKeep {
			b.stashKeep = nil
		} else {
			b.stashDeposit = nil
		}
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[Stash] Reset %s list to default.", kind))
		return
	case "clear":
		b.mu.Lock()
		if isKeep {
			b.stashKeep = []string{}
		} else {
			b.stashDeposit = nil
		}
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[Stash] Cleared %s list.", kind))
		return
	case "set":
		tokens := parseStashFilterTokens(args[1:])
		b.mu.Lock()
		if isKeep {
			b.stashKeep = tokens
		} else {
			b.stashDeposit = tokens
		}
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[Stash] %s = [%s]", kind, strings.Join(tokens, ", ")))
		return
	case "add":
		tokens := parseStashFilterTokens(args[1:])
		if len(tokens) == 0 {
			b.reply(fmt.Sprintf("Usage: stash %s add <block|item|armor|tool|food|totem|minecraft:id,...>", kind))
			return
		}
		b.mu.Lock()
		var cur []string
		if isKeep {
			cur = b.effectiveStashKeepLocked()
		} else {
			cur = append([]string(nil), b.stashDeposit...)
		}
		for _, tok := range tokens {
			exists := false
			for _, existing := range cur {
				if existing == tok {
					exists = true
					break
				}
			}
			if !exists {
				cur = append(cur, tok)
			}
		}
		if isKeep {
			b.stashKeep = cur
		} else {
			b.stashDeposit = cur
		}
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[Stash] %s = [%s]", kind, strings.Join(cur, ", ")))
		return
	case "remove", "rm", "del":
		tokens := parseStashFilterTokens(args[1:])
		if len(tokens) == 0 {
			b.reply(fmt.Sprintf("Usage: stash %s remove <keyword|id>", kind))
			return
		}
		rmSet := make(map[string]bool, len(tokens))
		for _, tok := range tokens {
			rmSet[tok] = true
		}
		b.mu.Lock()
		var cur []string
		if isKeep {
			cur = b.effectiveStashKeepLocked()
		} else {
			cur = append([]string(nil), b.stashDeposit...)
		}
		filtered := make([]string, 0, len(cur))
		for _, existing := range cur {
			if !rmSet[existing] {
				filtered = append(filtered, existing)
			}
		}
		if isKeep {
			b.stashKeep = filtered
		} else {
			b.stashDeposit = filtered
		}
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[Stash] %s = [%s]", kind, strings.Join(filtered, ", ")))
		return
	default:
		// Shorthand: `stash keep {minecraft:grass,item}` sets the list directly
		tokens := parseStashFilterTokens(args)
		b.mu.Lock()
		if isKeep {
			b.stashKeep = tokens
		} else {
			b.stashDeposit = tokens
		}
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[Stash] %s = [%s]", kind, strings.Join(tokens, ", ")))
	}
}

func matchesStashKeyword(name string, item protocol.ItemInstance, kw string) bool {
	lower := strings.ToLower(name)
	switch kw {
	case "block", "blocks":
		return isPlaceableBlockItem(lower, item)
	case "item", "items":
		return !isPlaceableBlockItem(lower, item)
	case "armor", "armour":
		_, _, ok := armorSlotAndTier(lower)
		return ok
	case "tool", "tools":
		for _, suffix := range []string{"_pickaxe", "_shovel", "_axe", "_hoe", "_sword"} {
			if strings.HasSuffix(lower, suffix) {
				return true
			}
		}
		switch lower {
		case "minecraft:fishing_rod", "minecraft:shears", "minecraft:flint_and_steel",
			"minecraft:brush", "minecraft:bow", "minecraft:crossbow", "minecraft:trident":
			return true
		}
		return false
	case "food":
		_, ok := foodPriority[lower]
		return ok
	case "totem":
		return lower == "minecraft:totem_of_undying"
	case "shield":
		return lower == "minecraft:shield"
	default:
		target := kw
		if !strings.Contains(target, ":") {
			target = "minecraft:" + target
		}
		return lower == target
	}
}

func (b *Bot) shouldSkipStashItemLocked(item protocol.ItemInstance) bool {
	if item.Stack.Count == 0 {
		return true
	}
	name := strings.ToLower(b.itemNamesByID[item.Stack.ItemType.NetworkID])
	for _, kw := range b.effectiveStashKeepLocked() {
		if matchesStashKeyword(name, item, kw) {
			return true
		}
	}
	if len(b.stashDeposit) > 0 {
		matchedDeposit := false
		for _, kw := range b.stashDeposit {
			if matchesStashKeyword(name, item, kw) {
				matchedDeposit = true
				break
			}
		}
		if !matchedDeposit {
			return true
		}
	}
	return false
}

func (b *Bot) maybeAutoStash() {
	b.mu.Lock()
	if !b.stashAuto || b.stashTarget == nil || b.stashRunning || b.conn == nil || !b.isInventoryFullLocked() {
		b.mu.Unlock()
		return
	}
	target := *b.stashTarget
	returnPos := vec3ToBlockPos(b.pos)
	wasAutoFish := b.autoFish
	wasMineActive := b.mineActive
	if wasAutoFish {
		b.autoFish = false
	}
	if wasMineActive {
		b.mineActive = false
	}
	b.stashRunning = true
	b.mu.Unlock()

	go func() {
		b.reply(fmt.Sprintf("[Stash] Inventory full! Stashing items at <%d, %d, %d>...", target.X(), target.Y(), target.Z()))
		b.runStashDeposit(target, true, &returnPos)
		if wasMineActive || wasAutoFish {
			b.mu.Lock()
			if wasMineActive && len(b.mineQueue) > 0 {
				b.mineActive = true
			}
			if wasAutoFish {
				b.autoFish = true
			}
			b.mu.Unlock()
		}
	}()
}

func (b *Bot) runStashDeposit(chestPos protocol.BlockPos, returnAfter bool, returnPos *protocol.BlockPos) {
	b.mu.Lock()
	b.stashRunning = true
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.stashRunning = false
		b.mu.Unlock()
	}()

	// Navigate close to chest if needed
	if !b.navigateNearPos(chestPos, 4.2, 30*time.Second) {
		b.reply(fmt.Sprintf("[Stash] Could not reach chest at <%d, %d, %d>.", chestPos.X(), chestPos.Y(), chestPos.Z()))
		return
	}

	b.mu.Lock()
	c := b.conn
	b.mu.Unlock()
	if c == nil {
		return
	}

	wID, err := b.openBlockContainer(c, chestPos)
	if err != nil {
		b.reply(fmt.Sprintf("[Stash] Failed to open chest: %v", err))
		return
	}
	defer b.closeBlockContainer(c, wID)

	// Wait briefly for container content if not already received
	time.Sleep(150 * time.Millisecond)

	deposited := b.depositNonEssentialItems(c)
	b.reply(fmt.Sprintf("[Stash] Deposited %d stack(s) into chest at <%d, %d, %d>.", deposited, chestPos.X(), chestPos.Y(), chestPos.Z()))

	if returnAfter && returnPos != nil {
		_ = b.navigateNearPos(*returnPos, 1.5, 30*time.Second)
	}
}

func (b *Bot) navigateNearPos(target protocol.BlockPos, maxDist float64, timeout time.Duration) bool {
	b.mu.Lock()
	pos := b.pos
	b.mu.Unlock()
	dx := float64(target.X()) + 0.5 - float64(pos.X())
	dy := float64(target.Y()) - float64(pos.Y())
	dz := float64(target.Z()) + 0.5 - float64(pos.Z())
	if math.Sqrt(dx*dx+dy*dy+dz*dz) <= maxDist {
		return true
	}

	b.StartPath(target, "")
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		b.mu.Lock()
		pos = b.pos
		active := b.pathActive
		b.mu.Unlock()
		dx = float64(target.X()) + 0.5 - float64(pos.X())
		dy = float64(target.Y()) - float64(pos.Y())
		dz = float64(target.Z()) + 0.5 - float64(pos.Z())
		if math.Sqrt(dx*dx+dy*dy+dz*dz) <= maxDist {
			b.stopPath()
			return true
		}
		if !active {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
	b.stopPath()
	return false
}

func (b *Bot) depositNonEssentialItems(c *minecraft.Conn) int {
	b.mu.Lock()
	containerID := b.containerContainerID
	if containerID == 0 {
		containerID = protocol.ContainerLevelEntity
	}
	// Estimate chest capacity (27 single, 54 double)
	maxChestSlots := 27
	for s := range b.containerItems {
		if int(s) >= 27 {
			maxChestSlots = 54
			break
		}
	}
	var toMove []int
	for i := 0; i < 36 && i < len(b.inventory); i++ {
		if !b.shouldSkipStashItemLocked(b.inventory[i]) {
			toMove = append(toMove, i)
		}
	}
	b.mu.Unlock()

	deposited := 0
	for _, invSlot := range toMove {
		b.mu.Lock()
		if invSlot >= len(b.inventory) {
			b.mu.Unlock()
			continue
		}
		item := b.inventory[invSlot]
		if item.Stack.Count == 0 {
			b.mu.Unlock()
			continue
		}
		dstSlot := -1
		for cs := 0; cs < maxChestSlots; cs++ {
			if existing, occupied := b.containerItems[byte(cs)]; !occupied || existing.Stack.Count == 0 {
				dstSlot = cs
				break
			}
		}
		b.mu.Unlock()

		if dstSlot < 0 {
			log.Printf("bebot: stash chest is full after %d stack(s)\n", deposited)
			break
		}

		srcCands := playerSlotCandidates(invSlot)
		if len(srcCands) == 0 {
			continue
		}
		srcCand := srcCands[0]
		cnt := item.Stack.Count
		if cnt > 255 {
			cnt = 255
		}

		take := &protocol.TakeStackRequestAction{}
		take.Count = byte(cnt)
		take.Source = stackReqSlotInfo(srcCand.container, srcCand.slot, item.StackNetworkID)
		take.Destination = stackReqSlotInfo(protocol.ContainerCursor, 0, 0)

		place := &protocol.PlaceStackRequestAction{}
		place.Count = byte(cnt)
		place.Source = stackReqSlotInfo(protocol.ContainerCursor, 0, item.StackNetworkID)
		place.Destination = stackReqSlotInfo(containerID, byte(dstSlot), 0)

		ok, _ := b.sendItemStackRequest(c, []protocol.StackRequestAction{take, place})
		if !ok {
			continue
		}

		b.mu.Lock()
		b.inventory[invSlot] = protocol.ItemInstance{}
		if byte(invSlot) == b.hotbarSlot {
			b.heldItem = protocol.ItemInstance{}
		}
		if b.containerItems == nil {
			b.containerItems = make(map[byte]protocol.ItemInstance)
		}
		b.containerItems[byte(dstSlot)] = item
		b.mu.Unlock()
		deposited++
		time.Sleep(15 * time.Millisecond)
	}
	return deposited
}
