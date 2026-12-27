package bot

import (
	"fmt"
	"log"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

func (b *Bot) selectHotbar(slot byte) {
	b.selectHotbarInternal(slot, false)
}

func (b *Bot) selectHotbarQuiet(slot byte) {
	b.selectHotbarInternal(slot, true)
}

// selectInventoryItem ensures an item matching matchFn is held in the active hotbar slot,
// checking heldItem first, then hotbar slots 0..8, then swapping from main inventory 9..35.
func (b *Bot) selectInventoryItem(matchFn func(cleanName string, item protocol.ItemInstance) bool, settleDelay time.Duration) (string, bool) {
	b.mu.Lock()
	c := b.conn
	if c == nil {
		b.mu.Unlock()
		return "", false
	}
	if b.heldItem.Stack.Count > 0 {
		name := b.itemNameLocked(b.heldItem.Stack.ItemType.NetworkID)
		clean := strings.TrimPrefix(strings.ToLower(name), "minecraft:")
		if matchFn(clean, b.heldItem) {
			b.mu.Unlock()
			return clean, true
		}
	}
	for slot := 0; slot < 9 && slot < len(b.inventory); slot++ {
		it := b.inventory[slot]
		if it.Stack.Count == 0 {
			continue
		}
		name := b.itemNameLocked(it.Stack.ItemType.NetworkID)
		clean := strings.TrimPrefix(strings.ToLower(name), "minecraft:")
		if matchFn(clean, it) {
			alreadySelected := byte(slot) == b.hotbarSlot
			b.mu.Unlock()
			if !alreadySelected {
				b.selectHotbarQuiet(byte(slot))
			}
			return clean, true
		}
	}

	srcSlot := -1
	matchedName := ""
	emptyHotbar := -1
	for slot := 0; slot < 9 && slot < len(b.inventory); slot++ {
		if b.inventory[slot].Stack.Count == 0 {
			emptyHotbar = slot
			break
		}
	}
	if emptyHotbar < 0 {
		emptyHotbar = 8
	}
	for slot := 9; slot < 36 && slot < len(b.inventory); slot++ {
		it := b.inventory[slot]
		if it.Stack.Count == 0 {
			continue
		}
		name := b.itemNameLocked(it.Stack.ItemType.NetworkID)
		clean := strings.TrimPrefix(strings.ToLower(name), "minecraft:")
		if matchFn(clean, it) {
			srcSlot = slot
			matchedName = clean
			break
		}
	}
	b.mu.Unlock()

	if srcSlot < 0 {
		return "", false
	}
	if !b.swapOrMoveSlot(c, srcSlot, emptyHotbar) {
		return "", false
	}
	b.selectHotbarQuiet(byte(emptyHotbar))
	if settleDelay > 0 {
		time.Sleep(settleDelay)
	}
	return matchedName, true
}

func (b *Bot) selectFishingRod() bool {
	_, ok := b.selectInventoryItem(func(clean string, _ protocol.ItemInstance) bool {
		return clean == "fishing_rod"
	}, 0)
	return ok
}

func (b *Bot) selectHotbarInternal(slot byte, quiet bool) {
	b.mu.Lock()
	c := b.conn
	entityID := b.entityID
	var item protocol.ItemInstance
	if int(slot) < len(b.inventory) {
		item = b.inventory[slot]
	}
	b.hotbarSlot = slot
	b.heldItem = item
	b.mu.Unlock()
	if c == nil {
		if !quiet {
			b.reply("Cannot change hotbar: bot is not connected.")
		}
		return
	}
	if err := c.WritePacket(&packet.MobEquipment{
		EntityRuntimeID: entityID,
		NewItem:         item,
		InventorySlot:   slot,
		HotBarSlot:      slot,
		WindowID:        0,
	}); err != nil {
		if !quiet {
			b.reply("Hotbar selection failed: " + ExplainError(err))
		}
		return
	}
	_ = c.Flush()
	if !quiet {
		b.reply(fmt.Sprintf("Selected hotbar slot %d.", slot))
	}
}

type slotCandidate struct {
	container byte
	slot      byte
}

func playerSlotCandidates(slot int) []slotCandidate {
	if slot >= 0 && slot <= 8 {
		return []slotCandidate{
			{container: protocol.ContainerHotBar, slot: byte(slot)},
			{container: protocol.ContainerCombinedHotBarAndInventory, slot: byte(slot)},
		}
	}
	if slot >= 9 && slot <= 35 {
		return []slotCandidate{
			{container: protocol.ContainerInventory, slot: byte(slot)},
			{container: protocol.ContainerCombinedHotBarAndInventory, slot: byte(slot)},
		}
	}
	return nil
}

func playerSlotContainer(slot int) (byte, byte, bool) {
	cands := playerSlotCandidates(slot)
	if len(cands) > 0 {
		return cands[0].container, cands[0].slot, true
	}
	return 0, 0, false
}

func stackReqSlotInfo(container, slot byte, stackID int32) protocol.StackRequestSlotInfo {
	return protocol.StackRequestSlotInfo{
		Container:      protocol.FullContainerName{ContainerID: container},
		Slot:           slot,
		StackNetworkID: stackID,
	}
}

func stackStatusName(status uint8) string {
	switch status {
	case protocol.ItemStackResponseStatusOK:
		return "OK"
	case protocol.ItemStackResponseStatusError:
		return "generic error"
	case protocol.ItemStackResponseStatusInvalidRequestActionType:
		return "invalid request action type"
	case protocol.ItemStackResponseStatusActionRequestNotAllowed:
		return "action request not allowed"
	case protocol.ItemStackResponseStatusInvalidItemNetId:
		return "invalid stack network ID"
	case protocol.ItemStackResponseStatusRequestAlreadyInProgress:
		return "request already in progress"
	case protocol.ItemStackResponseStatusResultTransferFailed:
		return "result transfer failed"
	case protocol.ItemStackResponseStatusFailedToValidateSrcSlot:
		return "failed to validate source slot"
	case protocol.ItemStackResponseStatusFailedToValidateDstSlot:
		return "failed to validate destination slot"
	case protocol.ItemStackResponseStatusInvalidTransferAmount:
		return "invalid transfer amount"
	case protocol.ItemStackResponseStatusCannotSwapItem:
		return "cannot swap item"
	case protocol.ItemStackResponseStatusCannotPlaceItem:
		return "cannot place item"
	case protocol.ItemStackResponseStatusInvalidRemovedAmount:
		return "invalid removed amount"
	case protocol.ItemStackResponseStatusCannotDropItem:
		return "cannot drop item"
	case protocol.ItemStackResponseStatusInvalidSourceContainer:
		return "invalid source container"
	case protocol.ItemStackResponseStatusScreenStackError:
		return "screen stack error"
	}
	return fmt.Sprintf("unknown status %d", status)
}

const (
	DropMethodFirstPerson = 1 // Method 1: packet.InventoryTransaction (First-Person World Drop, no container opened)
	DropMethodCursor      = 2 // Method 2: packet.ItemStackRequest via ContainerCursor (Cursor Drag & Drop, auto open/close container)
	DropMethodDirectStack = 3 // Method 3: packet.ItemStackRequest direct slot drop (GUI Q drop, auto open/close container)
)

func (b *Bot) openInventory(c *minecraft.Conn) (byte, bool) {
	b.mu.Lock()
	if b.containerActive && b.containerWindowID != 0 {
		wID := b.containerWindowID
		b.mu.Unlock()
		return wID, false
	}
	entityID := b.entityID
	b.containerActive = false
	b.containerWindowID = 0
	openCh := b.containerOpen
	b.mu.Unlock()

	if openCh != nil {
		select {
		case <-openCh:
		default:
		}
	}

	_ = c.WritePacket(&packet.Interact{
		ActionType:            packet.InteractActionOpenInventory,
		TargetEntityRuntimeID: entityID,
	})
	_ = c.Flush()

	if openCh != nil {
		select {
		case <-openCh:
			b.mu.Lock()
			wID := b.containerWindowID
			active := b.containerActive
			b.mu.Unlock()
			if active && wID != 0 {
				return wID, true
			}
		case <-time.After(500 * time.Millisecond):
		}
	} else {
		time.Sleep(50 * time.Millisecond)
	}
	return protocol.WindowIDInventory, true
}

// withOpenInventory opens the player's inventory screen (if not already open),
// runs fn, and closes the opened WindowID before returning.
func (b *Bot) withOpenInventory(c *minecraft.Conn, fn func() bool) bool {
	if c == nil || fn == nil {
		return false
	}
	wID, opened := b.openInventory(c)
	if opened {
		defer b.closeInventory(c, wID)
	}
	return fn()
}

// runInvAction executes tryStack (optionally wrapped in withOpenInventory when openUI is true),
// falling back to legacyFallback if tryStack returns false.
func (b *Bot) runInvAction(c *minecraft.Conn, openUI bool, tryStack func() bool, legacyFallback func() bool) bool {
	if tryStack != nil {
		var ok bool
		if openUI {
			ok = b.withOpenInventory(c, tryStack)
		} else {
			ok = tryStack()
		}
		if ok {
			return true
		}
	}
	if legacyFallback != nil {
		return legacyFallback()
	}
	return false
}

func (b *Bot) closeInventory(c *minecraft.Conn, wID byte) {
	b.mu.Lock()
	if wID == 0 || b.containerWindowID == wID {
		b.containerActive = false
		b.containerWindowID = 0
	}
	b.mu.Unlock()
	_ = c.WritePacket(&packet.ContainerClose{
		WindowID:      wID,
		ContainerType: 255, // protocol.ContainerTypeInventory (-1 as uint8)
		ServerSide:    false,
	})
	_ = c.Flush()
	time.Sleep(30 * time.Millisecond)
}

func (b *Bot) clearStackPending(id int32) {
	b.mu.Lock()
	delete(b.stackPending, id)
	b.mu.Unlock()
}

func (b *Bot) sendItemStackRequest(c *minecraft.Conn, actions []protocol.StackRequestAction) (bool, uint8) {
	b.mu.Lock()
	b.itemRequestID -= 2
	id := b.itemRequestID
	resp := make(chan uint8, 1)
	if b.stackPending == nil {
		b.stackPending = make(map[int32]chan uint8)
	}
	b.stackPending[id] = resp
	b.mu.Unlock()
	if err := c.WritePacket(&packet.ItemStackRequest{Requests: []protocol.ItemStackRequest{{RequestID: id, Actions: actions, FilterCause: -1}}}); err != nil {
		b.clearStackPending(id)
		b.reply("Item request failed: " + ExplainError(err))
		return false, 0
	}
	if err := c.Flush(); err != nil {
		b.clearStackPending(id)
		b.reply("Item request flush failed: " + ExplainError(err))
		return false, 0
	}
	select {
	case status := <-resp:
		return status == protocol.ItemStackResponseStatusOK, status
	case <-time.After(3 * time.Second):
		b.clearStackPending(id)
		return false, 0
	}
}

func (b *Bot) transferCmd(p []string) {
	b.invMu.Lock()
	defer b.invMu.Unlock()
	if len(p) != 3 {
		b.reply("Usage: transfer <slot a> <slot b>")
		return
	}
	slotA, errA := strconv.Atoi(p[1])
	slotB, errB := strconv.Atoi(p[2])
	b.mu.Lock()
	c := b.conn
	inventory := append([]protocol.ItemInstance(nil), b.inventory...)
	b.mu.Unlock()
	if errA != nil || errB != nil || slotA < 0 || slotB < 0 || slotA >= len(inventory) || slotB >= len(inventory) {
		b.reply("Usage: transfer <slot a> <slot b>")
		return
	}
	if c == nil {
		b.reply("Cannot transfer items: bot is not connected.")
		return
	}
	if slotA == slotB {
		b.reply("Cannot transfer an item to its own slot.")
		return
	}
	srcItem := inventory[slotA]
	dstItem := inventory[slotB]
	if srcItem.Stack.Count == 0 {
		b.reply(fmt.Sprintf("Slot %d is empty.", slotA))
		return
	}
	srcContainer, srcSlot, ok := playerSlotContainer(slotA)
	if !ok {
		b.reply(fmt.Sprintf("Slot %d is not a transferable inventory slot.", slotA))
		return
	}
	dstContainer, dstSlot, ok := playerSlotContainer(slotB)
	if !ok {
		b.reply(fmt.Sprintf("Slot %d is not a transferable inventory slot.", slotB))
		return
	}
	var actions []protocol.StackRequestAction
	verb := "Moved"
	if dstItem.Stack.Count == 0 {
		count := srcItem.Stack.Count
		if count > 255 {
			count = 255
		}
		take := &protocol.TakeStackRequestAction{}
		take.Count = byte(count)
		take.Source = stackReqSlotInfo(srcContainer, srcSlot, srcItem.StackNetworkID)
		take.Destination = stackReqSlotInfo(protocol.ContainerCursor, 0, 0)
		place := &protocol.PlaceStackRequestAction{}
		place.Count = byte(count)
		place.Source = stackReqSlotInfo(protocol.ContainerCursor, 0, srcItem.StackNetworkID)
		place.Destination = stackReqSlotInfo(dstContainer, dstSlot, 0)
		actions = []protocol.StackRequestAction{take, place}
	} else {
		swap := &protocol.SwapStackRequestAction{
			Source:      stackReqSlotInfo(srcContainer, srcSlot, srcItem.StackNetworkID),
			Destination: stackReqSlotInfo(dstContainer, dstSlot, dstItem.StackNetworkID),
		}
		actions = []protocol.StackRequestAction{swap}
		verb = "Swapped"
	}
	wID, opened := b.openInventory(c)
	if opened {
		defer b.closeInventory(c, wID)
	}
	ok, status := b.sendItemStackRequest(c, actions)
	if !ok {
		b.reply(fmt.Sprintf("Transfer failed (slot %d <-> %d): %s.", slotA, slotB, stackStatusName(status)))
		return
	}
	b.reply(fmt.Sprintf("%s %d item(s) from slot %d to slot %d.", verb, srcItem.Stack.Count, slotA, slotB))
}

func (b *Bot) sendHeldItem(c *minecraft.Conn) {
	b.mu.Lock()
	entityID := b.entityID
	slot := b.hotbarSlot
	item := b.heldItem
	b.mu.Unlock()
	if c == nil {
		return
	}
	if err := c.WritePacket(&packet.MobEquipment{
		EntityRuntimeID: entityID,
		NewItem:         item,
		InventorySlot:   slot,
		HotBarSlot:      slot,
		WindowID:        0,
	}); err != nil {
		log.Println("bebot: held-item update failed:", ExplainError(err))
	}
}

func (b *Bot) interactBed(pos protocol.BlockPos) {
	b.mu.Lock()
	c := b.conn
	if c == nil {
		b.mu.Unlock()
		b.reply("Cannot sleep: not connected.")
		return
	}
	hotbarSlot := b.hotbarSlot
	heldItem := b.heldItem
	curRuntimeID := b.blockRuntimeIDs[pos]
	if curRuntimeID == 0 && b.chunkCache != nil && b.chunkCache.IsEnabled() {
		if rid, ok := b.chunkCache.BlockAt(pos); ok && rid != 0 {
			curRuntimeID = rid
		}
	}
	b.mu.Unlock()

	centerPos := mgl32.Vec3{float32(pos.X()) + 0.5, float32(pos.Y()) + 0.5, float32(pos.Z()) + 0.5}
	eyePos := b.playerEyePos()
	diff := centerPos.Sub(eyePos)
	dist := diff.Len()
	if dist > 5.5 {
		b.reply(fmt.Sprintf("Bed at %v is too far away (%.1f blocks, max 5.5).", pos, dist))
		return
	}

	face := int32(1) // Top face (UP) is standard for beds
	// Bed hitbox height is 9/16 (0.5625); clicking at y=1.0 misses the bed surface on Bedrock.
	clickPos := mgl32.Vec3{0.5, 0.5625, 0.5}
	targetPos := mgl32.Vec3{
		float32(pos.X()) + clickPos.X(),
		float32(pos.Y()) + clickPos.Y(),
		float32(pos.Z()) + clickPos.Z(),
	}

	dx := float64(targetPos.X()) - float64(eyePos.X())
	dy := float64(targetPos.Y()) - float64(eyePos.Y())
	dz := float64(targetPos.Z()) - float64(eyePos.Z())
	horizontal := math.Sqrt(dx*dx + dz*dz)
	yaw := float32(0)
	if horizontal > 0.001 {
		yaw = float32(math.Atan2(-dx, dz) * 180 / math.Pi)
		if yaw < 0 {
			yaw += 360
		}
	}
	pitch := float32(-math.Atan2(dy, horizontal) * 180 / math.Pi)

	txData := protocol.UseItemTransactionData{
		ActionType:       protocol.UseItemActionClickBlock,
		TriggerType:      protocol.TriggerTypePlayerInput,
		BlockPosition:    pos,
		BlockFace:        face,
		HotBarSlot:       int32(hotbarSlot),
		HeldItem:         heldItem,
		Position:         eyePos,
		ClickedPosition:  clickPos,
		BlockRuntimeID:   curRuntimeID,
		ClientPrediction: protocol.ClientPredictionSuccess,
	}

	b.mu.Lock()
	b.facingYaw = yaw
	b.facingPitch = pitch
	b.idleYaw = yaw
	b.idlePitch = pitch
	b.spawnPos = pos
	b.isSleeping = true
	// Queue inside the active PlayerAuthInput tick (official Bedrock server-auth flow).
	b.placePending = &txData
	b.placePendingSwing = true
	b.mu.Unlock()

	// Wait 80ms (1-2 ticks) for moveTick to transmit PlayerAuthInput with ItemInteractionData
	time.Sleep(80 * time.Millisecond)

	log.Printf("bebot: interacted with bed via PlayerAuthInput at %v (dist=%.2f, runtimeID=%d)\n", pos, dist, curRuntimeID)
	b.reply(fmt.Sprintf("Interacted with bed at (%d, %d, %d). Send 'wakeup' to leave bed.", pos.X(), pos.Y(), pos.Z()))
}

func (b *Bot) wakeUp() {
	b.mu.Lock()
	c := b.conn
	entityID := b.entityID
	pos := b.spawnPos
	b.isSleeping = false
	b.mu.Unlock()

	if c == nil {
		b.reply("Cannot wake up: not connected.")
		return
	}
	_ = c.WritePacket(&packet.PlayerAction{
		EntityRuntimeID: entityID,
		ActionType:      protocol.PlayerActionStopSleeping,
		BlockPosition:   pos,
		ResultPosition:  pos,
		BlockFace:       -1,
	})
	_ = c.Flush()
	log.Printf("bebot: woke up from bed at %v\n", pos)
	b.reply("Woke up from bed.")
}

func (b *Bot) itemNameLocked(netID int32) string {
	if name, ok := b.itemNamesByID[netID]; ok && name != "" {
		return strings.TrimPrefix(name, "minecraft:")
	}
	return fmt.Sprintf("item_%d", netID)
}

func (b *Bot) itemName(netID int32) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.itemNameLocked(netID)
}

func (b *Bot) getFrontBlockPos() protocol.BlockPos {
	b.mu.Lock()
	yaw := b.facingYaw
	pitch := b.facingPitch
	b.mu.Unlock()
	eyePos := b.playerEyePos()

	yawRad := float64(yaw) * math.Pi / 180.0
	pitchRad := float64(pitch) * math.Pi / 180.0

	dx := -math.Sin(yawRad) * math.Cos(pitchRad)
	dy := -math.Sin(pitchRad)
	dz := math.Cos(yawRad) * math.Cos(pitchRad)

	fx := float64(eyePos.X()) + dx*1.5
	fy := float64(eyePos.Y()) + dy*1.5
	fz := float64(eyePos.Z()) + dz*1.5

	return protocol.BlockPos{
		int32(math.Floor(fx)),
		int32(math.Floor(fy)),
		int32(math.Floor(fz)),
	}
}

func (b *Bot) findFreePlayerSlot() (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.inventory) < 36 {
		grown := make([]protocol.ItemInstance, 36)
		copy(grown, b.inventory)
		b.inventory = grown
	}
	for i := 0; i < 36; i++ {
		if b.inventory[i].Stack.Count == 0 {
			return i, true
		}
	}
	return -1, false
}

func (b *Bot) findPlayerSlotForCount(netID int32, incoming int) (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.inventory) < 36 {
		grown := make([]protocol.ItemInstance, 36)
		copy(grown, b.inventory)
		b.inventory = grown
	}
	// First preference: existing stack of the same item that will not exceed 64 items
	if netID != 0 && incoming > 0 {
		for i := 0; i < 36; i++ {
			item := b.inventory[i]
			if item.Stack.ItemType.NetworkID == netID && item.Stack.Count > 0 && int(item.Stack.Count)+incoming <= 64 {
				return i, true
			}
		}
	}
	// Second preference: first empty slot
	for i := 0; i < 36; i++ {
		if b.inventory[i].Stack.Count == 0 {
			return i, true
		}
	}
	return -1, false
}

func (b *Bot) findPlayerSlotForItem(netID int32) (int, bool) {
	return b.findPlayerSlotForCount(netID, 1)
}

func (b *Bot) inventoryCmd(p []string) {
	b.mu.Lock()
	var lines []string
	itemCount := 0
	for i, item := range b.inventory {
		if item.Stack.Count > 0 {
			itemCount++
			name := b.itemNameLocked(item.Stack.ItemType.NetworkID)
			var nbtSummary string
			if item.Stack.NBTData != nil {
				if bID, ok := item.Stack.NBTData["bundle_id"]; ok {
					nbtSummary = fmt.Sprintf(" (bundle_id=%v)", bID)
				}
			}
			lines = append(lines, fmt.Sprintf("slot %d: %dx %s (netID=%d, stackNetID=%d)%s",
				i, item.Stack.Count, name, item.Stack.ItemType.NetworkID, item.StackNetworkID, nbtSummary))
		}
	}
	b.mu.Unlock()

	if len(lines) == 0 {
		b.reply("Bot inventory is empty.")
		return
	}
	log.Printf("bebot: inventory:\n  %s\n", strings.Join(lines, "\n  "))
	if len(lines) > 6 {
		b.reply(fmt.Sprintf("Inventory has %d item(s) in %d slot(s): %s... (and %d more)",
			itemCount, len(lines), strings.Join(lines[:6], ", "), len(lines)-6))
	} else {
		b.reply(fmt.Sprintf("Inventory (%d items): %s", itemCount, strings.Join(lines, ", ")))
	}
}

func isUnstackable(name string) bool {
	return strings.HasSuffix(name, "_sword") ||
		strings.HasSuffix(name, "_pickaxe") ||
		strings.HasSuffix(name, "_axe") ||
		strings.HasSuffix(name, "_shovel") ||
		strings.HasSuffix(name, "_hoe") ||
		strings.HasSuffix(name, "_helmet") ||
		strings.HasSuffix(name, "_chestplate") ||
		strings.HasSuffix(name, "_leggings") ||
		strings.HasSuffix(name, "_boots") ||
		strings.HasSuffix(name, "_boat") ||
		strings.HasSuffix(name, "_raft") ||
		strings.Contains(name, "minecart") ||
		strings.Contains(name, "potion") ||
		strings.Contains(name, "stew") ||
		strings.Contains(name, "soup") ||
		strings.HasPrefix(name, "music_disc_") ||
		name == "bow" || name == "crossbow" || name == "trident" || name == "mace" ||
		name == "shield" || name == "elytra" || name == "flint_and_steel" || name == "shears" ||
		name == "fishing_rod" || name == "brush" || name == "spyglass" || name == "saddle" ||
		name == "totem_of_undying" || name == "bundle" || strings.HasSuffix(name, "_bundle") ||
		name == "enchanted_book" || name == "written_book" || name == "writable_book" ||
		name == "goat_horn" || name == "milk_bucket" || name == "ominous_bottle"
}

func isStack16(name string) bool {
	return name == "ender_pearl" || name == "egg" || name == "snowball" ||
		name == "honey_bottle" || name == "bucket" ||
		strings.HasSuffix(name, "_sign") || strings.HasSuffix(name, "_hanging_sign") ||
		strings.HasSuffix(name, "_banner")
}

func (b *Bot) itemMaxStackSize(item protocol.ItemInstance) int {
	if item.Stack.Count == 0 {
		return 64
	}
	if item.Stack.Count > 16 {
		return 64
	}
	name := b.itemName(item.Stack.ItemType.NetworkID)
	name = strings.ToLower(strings.TrimPrefix(name, "minecraft:"))

	if item.Stack.NBTData != nil {
		if _, hasDmg := item.Stack.NBTData["Damage"]; hasDmg {
			return 1
		}
	}
	if item.Stack.Count == 1 && isUnstackable(name) {
		return 1
	}
	if isStack16(name) {
		return 16
	}
	return 64
}

func canItemsMerge(a, b protocol.ItemInstance, maxStack int) bool {
	if a.Stack.Count == 0 || b.Stack.Count == 0 {
		return false
	}
	if maxStack <= 1 {
		return false
	}
	if int(a.Stack.Count) >= maxStack {
		return false
	}
	if a.Stack.ItemType.NetworkID != b.Stack.ItemType.NetworkID {
		return false
	}
	if a.Stack.ItemType.MetadataValue != b.Stack.ItemType.MetadataValue {
		return false
	}
	if !reflect.DeepEqual(a.Stack.NBTData, b.Stack.NBTData) {
		return false
	}
	return true
}

func (b *Bot) transferSlotItem(c *minecraft.Conn, srcSlot, dstSlot, count int) bool {
	if count <= 0 || srcSlot == dstSlot {
		return false
	}
	b.mu.Lock()
	if srcSlot >= len(b.inventory) || dstSlot >= len(b.inventory) {
		b.mu.Unlock()
		return false
	}
	srcItem := b.inventory[srcSlot]
	dstItem := b.inventory[dstSlot]
	b.mu.Unlock()

	if srcItem.Stack.Count == 0 || int(srcItem.Stack.Count) < count {
		return false
	}

	// Try ItemStackRequest first
	wID, opened := b.openInventory(c)
	if opened {
		defer b.closeInventory(c, wID)
	}

	srcCands := playerSlotCandidates(srcSlot)
	dstCands := playerSlotCandidates(dstSlot)

	reqSucceeded := false
	if len(srcCands) > 0 && len(dstCands) > 0 {
		srcCand := srcCands[0]
		dstCand := dstCands[0]

		take := &protocol.TakeStackRequestAction{}
		take.Count = byte(count)
		take.Source = stackReqSlotInfo(srcCand.container, srcCand.slot, srcItem.StackNetworkID)
		take.Destination = stackReqSlotInfo(protocol.ContainerCursor, 0, 0)

		place := &protocol.PlaceStackRequestAction{}
		place.Count = byte(count)
		place.Source = stackReqSlotInfo(protocol.ContainerCursor, 0, srcItem.StackNetworkID)
		place.Destination = stackReqSlotInfo(dstCand.container, dstCand.slot, dstItem.StackNetworkID)

		ok, _ := b.sendItemStackRequest(c, []protocol.StackRequestAction{take, place})
		if ok {
			reqSucceeded = true
		}
	}

	if reqSucceeded {
		b.mu.Lock()
		if int(b.inventory[srcSlot].Stack.Count) <= count {
			b.inventory[srcSlot] = protocol.ItemInstance{}
		} else {
			b.inventory[srcSlot].Stack.Count -= uint16(count)
		}
		if b.inventory[dstSlot].Stack.Count == 0 {
			b.inventory[dstSlot] = srcItem
			b.inventory[dstSlot].Stack.Count = uint16(count)
		} else {
			b.inventory[dstSlot].Stack.Count += uint16(count)
		}
		if byte(srcSlot) == b.hotbarSlot {
			b.heldItem = b.inventory[srcSlot]
		}
		if byte(dstSlot) == b.hotbarSlot {
			b.heldItem = b.inventory[dstSlot]
		}
		b.mu.Unlock()
		b.sendHeldItem(c)
		time.Sleep(15 * time.Millisecond)
		return true
	}

	// Fallback to balanced packet.InventoryTransaction
	newSrc := srcItem
	if int(srcItem.Stack.Count) <= count {
		newSrc = protocol.ItemInstance{}
	} else {
		newSrc.Stack.Count -= uint16(count)
	}

	newDst := dstItem
	if dstItem.Stack.Count == 0 {
		newDst = srcItem
		newDst.Stack.Count = uint16(count)
	} else {
		newDst.Stack.Count += uint16(count)
	}

	tx := &packet.InventoryTransaction{
		Actions: []protocol.InventoryAction{
			{
				SourceType:    protocol.InventoryActionSourceContainer,
				WindowID:      protocol.Option(int8(protocol.WindowIDInventory)),
				InventorySlot: uint32(srcSlot),
				OldItem:       srcItem,
				NewItem:       newSrc,
			},
			{
				SourceType:    protocol.InventoryActionSourceContainer,
				WindowID:      protocol.Option(int8(protocol.WindowIDInventory)),
				InventorySlot: uint32(dstSlot),
				OldItem:       dstItem,
				NewItem:       newDst,
			},
		},
		TransactionData: &protocol.NormalTransactionData{},
	}
	if err := c.WritePacket(tx); err != nil {
		log.Printf("bebot: sort-inv transfer tx slot %d -> %d failed: %v\n", srcSlot, dstSlot, err)
		return false
	}
	_ = c.Flush()

	b.mu.Lock()
	b.inventory[srcSlot] = newSrc
	b.inventory[dstSlot] = newDst
	if byte(srcSlot) == b.hotbarSlot {
		b.heldItem = newSrc
	}
	if byte(dstSlot) == b.hotbarSlot {
		b.heldItem = newDst
	}
	b.mu.Unlock()
	b.sendHeldItem(c)
	time.Sleep(15 * time.Millisecond)
	return true
}

func (b *Bot) swapOrMoveSlot(c *minecraft.Conn, srcSlot, dstSlot int) bool {
	if srcSlot == dstSlot {
		return true
	}
	b.mu.Lock()
	if srcSlot >= len(b.inventory) || dstSlot >= len(b.inventory) {
		b.mu.Unlock()
		return false
	}
	srcItem := b.inventory[srcSlot]
	dstItem := b.inventory[dstSlot]
	b.mu.Unlock()

	if srcItem.Stack.Count == 0 && dstItem.Stack.Count == 0 {
		return true
	}

	tryStack := func() bool {
		srcContainer, srcSlotID, ok1 := playerSlotContainer(srcSlot)
		dstContainer, dstSlotID, ok2 := playerSlotContainer(dstSlot)
		if !ok1 || !ok2 || srcItem.StackNetworkID == 0 {
			return false
		}
		if dstItem.Stack.Count == 0 {
			count := srcItem.Stack.Count
			if count > 255 {
				count = 255
			}
			take := &protocol.TakeStackRequestAction{}
			take.Count = byte(count)
			take.Source = stackReqSlotInfo(srcContainer, srcSlotID, srcItem.StackNetworkID)
			take.Destination = stackReqSlotInfo(protocol.ContainerCursor, 0, 0)

			place := &protocol.PlaceStackRequestAction{}
			place.Count = byte(count)
			place.Source = stackReqSlotInfo(protocol.ContainerCursor, 0, srcItem.StackNetworkID)
			place.Destination = stackReqSlotInfo(dstContainer, dstSlotID, 0)

			ok, _ := b.sendItemStackRequest(c, []protocol.StackRequestAction{take, place})
			return ok
		}
		if dstItem.StackNetworkID == 0 {
			return false
		}
		swap := &protocol.SwapStackRequestAction{
			Source:      stackReqSlotInfo(srcContainer, srcSlotID, srcItem.StackNetworkID),
			Destination: stackReqSlotInfo(dstContainer, dstSlotID, dstItem.StackNetworkID),
		}
		ok, _ := b.sendItemStackRequest(c, []protocol.StackRequestAction{swap})
		return ok
	}

	legacyFallback := func() bool {
		tx := &packet.InventoryTransaction{
			Actions: []protocol.InventoryAction{
				{
					SourceType:    protocol.InventoryActionSourceContainer,
					WindowID:      protocol.Option(int8(protocol.WindowIDInventory)),
					InventorySlot: uint32(srcSlot),
					OldItem:       srcItem,
					NewItem:       dstItem,
				},
				{
					SourceType:    protocol.InventoryActionSourceContainer,
					WindowID:      protocol.Option(int8(protocol.WindowIDInventory)),
					InventorySlot: uint32(dstSlot),
					OldItem:       dstItem,
					NewItem:       srcItem,
				},
			},
			TransactionData: &protocol.NormalTransactionData{},
		}
		if err := c.WritePacket(tx); err != nil {
			log.Printf("bebot: sort-inv swap tx slot %d <-> %d failed: %v\n", srcSlot, dstSlot, err)
			return false
		}
		_ = c.Flush()
		return true
	}

	if !b.runInvAction(c, true, tryStack, legacyFallback) {
		return false
	}

	b.mu.Lock()
	b.inventory[srcSlot] = dstItem
	b.inventory[dstSlot] = srcItem
	if byte(srcSlot) == b.hotbarSlot {
		b.heldItem = dstItem
	}
	if byte(dstSlot) == b.hotbarSlot {
		b.heldItem = srcItem
	}
	b.mu.Unlock()
	b.sendHeldItem(c)
	time.Sleep(15 * time.Millisecond)
	return true
}

func (b *Bot) sortInventoryCmd(p []string) {
	b.invMu.Lock()
	defer b.invMu.Unlock()

	b.mu.Lock()
	c := b.conn
	if c == nil {
		b.mu.Unlock()
		b.reply("Cannot sort inventory: bot is not connected.")
		return
	}
	invLen := len(b.inventory)
	if invLen > 36 {
		invLen = 36
	}
	inv := make([]protocol.ItemInstance, invLen)
	copy(inv, b.inventory[:invLen])
	b.mu.Unlock()

	initialSlots := 0
	for _, it := range inv {
		if it.Stack.Count > 0 {
			initialSlots++
		}
	}
	if initialSlots == 0 {
		b.reply("Inventory is empty, nothing to sort.")
		return
	}

	// Phase 1: Merge partial stacks to minimize slots taken
	merges := 0
	for i := 0; i < len(inv); i++ {
		if inv[i].Stack.Count == 0 {
			continue
		}
		maxStack := b.itemMaxStackSize(inv[i])
		if maxStack <= 1 || int(inv[i].Stack.Count) >= maxStack {
			continue
		}
		for j := i + 1; j < len(inv); j++ {
			if inv[j].Stack.Count == 0 {
				continue
			}
			if canItemsMerge(inv[i], inv[j], maxStack) {
				needed := maxStack - int(inv[i].Stack.Count)
				transferCount := int(inv[j].Stack.Count)
				if transferCount > needed {
					transferCount = needed
				}
				if transferCount > 0 {
					if b.transferSlotItem(c, j, i, transferCount) {
						merges++
						b.mu.Lock()
						copy(inv, b.inventory[:invLen])
						b.mu.Unlock()
					}
					if int(inv[i].Stack.Count) >= maxStack {
						break
					}
				}
			}
		}
	}

	// Phase 2: Group identical items together and compact to earliest slots
	type itemRef struct {
		slot int
		item protocol.ItemInstance
		name string
	}
	var nonEmpties []itemRef
	b.mu.Lock()
	for s := 0; s < invLen && s < len(b.inventory); s++ {
		it := b.inventory[s]
		if it.Stack.Count > 0 {
			nonEmpties = append(nonEmpties, itemRef{
				slot: s,
				item: it,
				name: b.itemNameLocked(it.Stack.ItemType.NetworkID),
			})
		}
	}
	b.mu.Unlock()

	// Sort the non-empty item list to establish desired grouping:
	// 1. Group by Item Name (alphabetical)
	// 2. NetworkID
	// 3. Descending by Stack Count (full stacks first)
	// 4. Metadata value
	sort.SliceStable(nonEmpties, func(i, j int) bool {
		if nonEmpties[i].name != nonEmpties[j].name {
			return nonEmpties[i].name < nonEmpties[j].name
		}
		if nonEmpties[i].item.Stack.ItemType.NetworkID != nonEmpties[j].item.Stack.ItemType.NetworkID {
			return nonEmpties[i].item.Stack.ItemType.NetworkID < nonEmpties[j].item.Stack.ItemType.NetworkID
		}
		if nonEmpties[i].item.Stack.Count != nonEmpties[j].item.Stack.Count {
			return nonEmpties[i].item.Stack.Count > nonEmpties[j].item.Stack.Count
		}
		return nonEmpties[i].item.Stack.ItemType.MetadataValue < nonEmpties[j].item.Stack.ItemType.MetadataValue
	})

	moves := 0
	for targetSlot := 0; targetSlot < len(nonEmpties); targetSlot++ {
		desired := nonEmpties[targetSlot]

		b.mu.Lock()
		curSlot := -1
		for s := targetSlot; s < invLen && s < len(b.inventory); s++ {
			it := b.inventory[s]
			if it.Stack.Count == desired.item.Stack.Count &&
				it.Stack.ItemType.NetworkID == desired.item.Stack.ItemType.NetworkID &&
				it.Stack.ItemType.MetadataValue == desired.item.Stack.ItemType.MetadataValue &&
				reflect.DeepEqual(it.Stack.NBTData, desired.item.Stack.NBTData) {
				curSlot = s
				break
			}
		}
		b.mu.Unlock()

		if curSlot != -1 && curSlot != targetSlot {
			if b.swapOrMoveSlot(c, curSlot, targetSlot) {
				moves++
			}
		}
	}

	b.mu.Lock()
	finalSlots := 0
	for s := 0; s < invLen && s < len(b.inventory); s++ {
		if b.inventory[s].Stack.Count > 0 {
			finalSlots++
		}
	}
	b.mu.Unlock()

	if merges == 0 && moves == 0 {
		b.reply(fmt.Sprintf("Inventory is already sorted and compacted (%d item(s) in %d slot(s)).", initialSlots, initialSlots))
		return
	}

	b.reply(fmt.Sprintf("Inventory sorted and compacted! Occupied slots reduced from %d to %d (%d stack merge(s), %d move(s)).",
		initialSlots, finalSlots, merges, moves))
}
