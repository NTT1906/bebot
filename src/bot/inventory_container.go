package bot

import (
	"fmt"
	"log"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

func (b *Bot) parseContainerPos(p []string) (protocol.BlockPos, []string, error) {
	if len(p) >= 4 {
		x, errX := strconv.Atoi(p[1])
		y, errY := strconv.Atoi(p[2])
		z, errZ := strconv.Atoi(p[3])
		if errX == nil && errY == nil && errZ == nil {
			return protocol.BlockPos{int32(x), int32(y), int32(z)}, p[4:], nil
		}
	}
	if len(p) >= 2 && strings.EqualFold(p[1], "front") {
		return b.getFrontBlockPos(), p[2:], nil
	}
	return b.getFrontBlockPos(), p[1:], nil
}

func horizontalBlockFace(eyePos mgl32.Vec3, blockPos protocol.BlockPos) int32 {
	dx := float32(blockPos.X()) + 0.5 - eyePos.X()
	dz := float32(blockPos.Z()) + 0.5 - eyePos.Z()
	if math.Abs(float64(dx)) >= math.Abs(float64(dz)) {
		if dx > 0 {
			return 4
		}
		return 5
	}
	if dz > 0 {
		return 2
	}
	return 3
}

func (b *Bot) openBlockContainer(c *minecraft.Conn, pos protocol.BlockPos) (byte, error) {
	b.mu.Lock()
	hotbarSlot := b.hotbarSlot
	heldItem := b.heldItem
	entityID := b.entityID
	b.containerOpening = true
	b.containerActive = false
	b.containerContentReceived = false
	b.containerItems = make(map[byte]protocol.ItemInstance)
	b.containerPos = pos
	b.containerContainerID = protocol.ContainerLevelEntity
	b.mu.Unlock()

	// Drain any leftover buffered signals from previous container operations
	for {
		select {
		case <-b.containerOpen:
		case <-b.containerContent:
		default:
			goto Drained
		}
	}
Drained:

	defer func() {
		b.mu.Lock()
		b.containerOpening = false
		b.mu.Unlock()
	}()

	centerPos := mgl32.Vec3{float32(pos.X()) + 0.5, float32(pos.Y()) + 0.5, float32(pos.Z()) + 0.5}
	eyePos := b.playerEyePos()
	diff := centerPos.Sub(eyePos)
	dist := diff.Len()
	if dist > 6.0 {
		return 0, fmt.Errorf("container at %v is too far (%.1f blocks, max 6.0)", pos, dist)
	}

	face := determineBlockFace(eyePos, pos)
	clickPos := faceClickPosition(face)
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

	b.mu.Lock()
	b.facingYaw = yaw
	b.facingPitch = pitch
	b.idleYaw = yaw
	b.idlePitch = pitch
	runtimeID := uint32(0)
	if rid, ok := b.blockRuntimeIDs[pos]; ok {
		runtimeID = rid
	}
	b.mu.Unlock()

	// Wait 100ms for moveTick to transmit updated facing yaw and pitch to the server
	time.Sleep(100 * time.Millisecond)

	b.mu.Lock()
	botPos := b.pos
	hotbarSlot = b.hotbarSlot
	heldItem = b.heldItem
	b.mu.Unlock()

	log.Printf("bebot: opening container at %v from bot pos (%.2f, %.2f, %.2f) (dist=%.2f, face=%d, yaw=%.1f, pitch=%.1f, runtimeID=%d)\n", pos, botPos.X(), botPos.Y(), botPos.Z(), dist, face, yaw, pitch, runtimeID)

	sendOpenWithFace := func(f int32) {
		cp := faceClickPosition(f)
		b.mu.Lock()
		curRuntimeID, _ := b.blockRuntimeIDLocked(pos)
		b.mu.Unlock()

		b.markPacketSent(fmt.Sprintf("InventoryTransaction (UseItemActionClickBlock pos=%v face=%d runtimeID=%d)", pos, f, curRuntimeID))
		_ = c.WritePacket(&packet.InventoryTransaction{
			TransactionData: &protocol.UseItemTransactionData{
				ActionType:       protocol.UseItemActionClickBlock,
				TriggerType:      protocol.TriggerTypePlayerInput,
				BlockPosition:    pos,
				BlockFace:        f,
				HotBarSlot:       int32(hotbarSlot),
				HeldItem:         heldItem,
				Position:         botPos,
				ClickedPosition:  cp,
				BlockRuntimeID:   curRuntimeID,
				ClientPrediction: protocol.ClientPredictionSuccess,
			},
		})
		_ = c.WritePacket(&packet.Animate{
			ActionType:      packet.AnimateActionSwingArm,
			EntityRuntimeID: entityID,
		})
		_ = c.Flush()
	}

	sendOpenWithFace(face)

	timer := time.NewTimer(3500 * time.Millisecond)
	defer timer.Stop()
	retryTimer := time.NewTimer(1500 * time.Millisecond)
	defer retryTimer.Stop()

	for {
		select {
		case <-b.containerContent:
			b.mu.Lock()
			wID := b.containerWindowID
			received := b.containerContentReceived
			b.mu.Unlock()
			if received {
				return wID, nil
			}

		case <-b.containerOpen:
			b.mu.Lock()
			wID := b.containerWindowID
			received := b.containerContentReceived
			b.mu.Unlock()
			if received {
				return wID, nil
			}
			// ContainerOpen arrived, wait for InventoryContent to arrive
			select {
			case <-b.containerContent:
				b.mu.Lock()
				wID = b.containerWindowID
				b.mu.Unlock()
				return wID, nil
			case <-time.After(1500 * time.Millisecond):
				return wID, nil
			}

		case rid := <-b.containerRuntimeIDUpdated:
			b.mu.Lock()
			active := b.containerActive
			b.mu.Unlock()
			if !active {
				log.Printf("bebot: received container UpdateBlock pos=%v runtimeID=%d, immediately re-trying open...\n", pos, rid)
				sendOpenWithFace(face)
			}

		case <-retryTimer.C:
			b.mu.Lock()
			active := b.containerActive
			b.mu.Unlock()
			if !active {
				altFace := horizontalBlockFace(eyePos, pos)
				log.Printf("bebot: retrying container open at %v with face=%d...\n", pos, altFace)
				sendOpenWithFace(altFace)
			}

		case <-timer.C:
			return 0, fmt.Errorf("timeout waiting for container to open at %v (ensure target block has an inventory)", pos)
		}
	}
}

func (b *Bot) closeBlockContainer(c *minecraft.Conn, windowID byte) {
	b.mu.Lock()
	cType := b.containerType
	b.containerActive = false
	b.containerWindowID = 0
	b.mu.Unlock()
	_ = c.WritePacket(&packet.ContainerClose{
		WindowID:      windowID,
		ContainerType: cType,
		ServerSide:    false,
	})
	_ = c.Flush()
}


func (b *Bot) lootCmd(p []string) {
	b.mu.Lock()
	c := b.conn
	b.mu.Unlock()
	if c == nil {
		b.reply("Cannot loot: bot is not connected.")
		return
	}

	pos, _, err := b.parseContainerPos(p)
	if err != nil {
		b.reply("Usage: loot [x y z] or loot front")
		return
	}

	b.invMu.Lock()
	defer b.invMu.Unlock()

	wID, err := b.openBlockContainer(c, pos)
	if err != nil {
		b.reply("Failed to open container: " + err.Error())
		return
	}
	defer b.closeBlockContainer(c, wID)

	b.mu.Lock()
	containerID := b.containerContainerID
	if containerID == 0 {
		containerID = protocol.ContainerLevelEntity
	}
	var slots []byte
	for s, item := range b.containerItems {
		if item.Stack.Count > 0 {
			slots = append(slots, s)
		}
	}
	b.mu.Unlock()

	if len(slots) == 0 {
		b.reply(fmt.Sprintf("Container at (%d, %d, %d) is empty.", pos.X(), pos.Y(), pos.Z()))
		return
	}

	sort.Slice(slots, func(i, j int) bool { return slots[i] < slots[j] })

	lootedCount := 0
	var lootedSummary []string
	for _, cSlot := range slots {
		b.mu.Lock()
		if !b.containerActive {
			b.mu.Unlock()
			break
		}
		cItem := b.containerItems[cSlot]
		b.mu.Unlock()

		if cItem.Stack.Count == 0 {
			continue
		}

		dstSlot, ok := b.findFreePlayerSlot()
		if !ok {
			b.reply("Player inventory is full!")
			break
		}

		dstContainer, dstSlotInContainer, ok := playerSlotContainer(dstSlot)
		if !ok {
			continue
		}

		count := int(cItem.Stack.Count)
		if count > 255 {
			count = 255
		}

		take := &protocol.TakeStackRequestAction{}
		take.Count = byte(count)
		take.Source = stackReqSlotInfo(containerID, cSlot, cItem.StackNetworkID)
		take.Destination = stackReqSlotInfo(protocol.ContainerCursor, 0, 0)
		place := &protocol.PlaceStackRequestAction{}
		place.Count = byte(count)
		place.Source = stackReqSlotInfo(protocol.ContainerCursor, 0, cItem.StackNetworkID)
		place.Destination = stackReqSlotInfo(dstContainer, dstSlotInContainer, 0)

		reqOk, status := b.sendItemStackRequest(c, []protocol.StackRequestAction{take, place})
		if !reqOk {
			log.Printf("bebot: loot slot %d failed: %s\n", cSlot, stackStatusName(status))
			continue
		}

		b.mu.Lock()
		if len(b.inventory) <= dstSlot {
			grown := make([]protocol.ItemInstance, dstSlot+1)
			copy(grown, b.inventory)
			b.inventory = grown
		}
		b.inventory[dstSlot] = cItem
		delete(b.containerItems, cSlot)
		b.mu.Unlock()

		lootedCount++
		name := b.itemName(cItem.Stack.ItemType.NetworkID)
		if len(lootedSummary) < 5 {
			lootedSummary = append(lootedSummary, fmt.Sprintf("%dx %s", count, name))
		}

		time.Sleep(40 * time.Millisecond)
	}

	if lootedCount == 0 {
		b.reply(fmt.Sprintf("Could not take any items from container at (%d, %d, %d).", pos.X(), pos.Y(), pos.Z()))
		return
	}

	details := strings.Join(lootedSummary, ", ")
	if lootedCount > len(lootedSummary) {
		details += fmt.Sprintf(" and %d more", lootedCount-len(lootedSummary))
	}
	b.reply(fmt.Sprintf("Looted %d item stack(s) from container at (%d, %d, %d): %s.", lootedCount, pos.X(), pos.Y(), pos.Z(), details))
}

func (b *Bot) takeCmd(p []string) {
	b.mu.Lock()
	c := b.conn
	b.mu.Unlock()
	if c == nil {
		b.reply("Cannot take item: bot is not connected.")
		return
	}

	pos, rem, err := b.parseContainerPos(p)
	if err != nil || len(rem) < 1 {
		b.reply("Usage: take [x y z] <slot> [count] or take <slot> [count]")
		return
	}

	slotNum, err := strconv.Atoi(rem[0])
	if err != nil || slotNum < 0 || slotNum > 255 {
		b.reply("Invalid slot number. Expected 0-255.")
		return
	}
	cSlot := byte(slotNum)

	reqCount := 0
	if len(rem) >= 2 {
		if val, err := strconv.Atoi(rem[1]); err == nil && val > 0 {
			reqCount = val
		}
	}

	b.invMu.Lock()
	defer b.invMu.Unlock()

	wID, err := b.openBlockContainer(c, pos)
	if err != nil {
		b.reply("Failed to open container: " + err.Error())
		return
	}
	defer b.closeBlockContainer(c, wID)

	b.mu.Lock()
	containerID := b.containerContainerID
	if containerID == 0 {
		containerID = protocol.ContainerLevelEntity
	}
	cItem, hasItem := b.containerItems[cSlot]
	b.mu.Unlock()

	if !hasItem || cItem.Stack.Count == 0 {
		b.reply(fmt.Sprintf("Slot %d in container at (%d, %d, %d) is empty.", cSlot, pos.X(), pos.Y(), pos.Z()))
		return
	}

	count := int(cItem.Stack.Count)
	if reqCount > 0 && reqCount < count {
		count = reqCount
	}
	if count > 255 {
		count = 255
	}

	dstSlot, ok := b.findFreePlayerSlot()
	if !ok {
		b.reply("Player inventory is full!")
		return
	}

	dstContainer, dstSlotInContainer, ok := playerSlotContainer(dstSlot)
	if !ok {
		b.reply("Could not map player destination slot.")
		return
	}

	take := &protocol.TakeStackRequestAction{}
	take.Count = byte(count)
	take.Source = stackReqSlotInfo(containerID, cSlot, cItem.StackNetworkID)
	take.Destination = stackReqSlotInfo(protocol.ContainerCursor, 0, 0)
	place := &protocol.PlaceStackRequestAction{}
	place.Count = byte(count)
	place.Source = stackReqSlotInfo(protocol.ContainerCursor, 0, cItem.StackNetworkID)
	place.Destination = stackReqSlotInfo(dstContainer, dstSlotInContainer, 0)

	reqOk, status := b.sendItemStackRequest(c, []protocol.StackRequestAction{take, place})
	if !reqOk {
		b.reply(fmt.Sprintf("Take failed (slot %d): %s.", cSlot, stackStatusName(status)))
		return
	}

	b.mu.Lock()
	if len(b.inventory) <= dstSlot {
		grown := make([]protocol.ItemInstance, dstSlot+1)
		copy(grown, b.inventory)
		b.inventory = grown
	}
	newItem := cItem
	newItem.Stack.Count = uint16(count)
	b.inventory[dstSlot] = newItem

	if int(cItem.Stack.Count) > count {
		cItem.Stack.Count -= uint16(count)
		b.containerItems[cSlot] = cItem
	} else {
		delete(b.containerItems, cSlot)
	}
	b.mu.Unlock()

	name := b.itemName(cItem.Stack.ItemType.NetworkID)
	b.reply(fmt.Sprintf("Took %dx %s from slot %d of container at (%d, %d, %d) into inventory slot %d.", count, name, cSlot, pos.X(), pos.Y(), pos.Z(), dstSlot))
}

func (b *Bot) viewContainerCmd(p []string) {
	b.mu.Lock()
	c := b.conn
	b.mu.Unlock()
	if c == nil {
		b.reply("Cannot view container: bot is not connected.")
		return
	}

	pos, _, err := b.parseContainerPos(p)
	if err != nil {
		b.reply("Usage: container [x y z] or container front")
		return
	}

	b.invMu.Lock()
	defer b.invMu.Unlock()

	wID, err := b.openBlockContainer(c, pos)
	if err != nil {
		b.mu.Lock()
		te, hasTE := b.containerTileEntities[pos]
		b.mu.Unlock()
		if hasTE {
			if items, ok := te["Items"].([]any); ok && len(items) > 0 {
				var itemsSummary []string
				for _, rawItem := range items {
					if itMap, ok := rawItem.(map[string]any); ok {
						name, _ := itMap["Name"].(string)
						count, _ := itMap["Count"].(byte)
						slot, _ := itMap["Slot"].(byte)
						itemsSummary = append(itemsSummary, fmt.Sprintf("Slot %d: %dx %s", slot, count, strings.TrimPrefix(name, "minecraft:")))
						if len(itemsSummary) >= 10 {
							remaining := len(items) - 10
							if remaining > 0 {
								itemsSummary = append(itemsSummary, fmt.Sprintf("...and %d more item(s)", remaining))
							}
							break
						}
					}
				}
				b.reply(fmt.Sprintf("Container at (%d, %d, %d) has %d item(s) (from tile entity cache):\n%s", pos.X(), pos.Y(), pos.Z(), len(items), strings.Join(itemsSummary, "\n")))
				return
			}
		}
		b.reply("Failed to open container: " + err.Error())
		return
	}
	defer b.closeBlockContainer(c, wID)

	b.mu.Lock()
	var slots []byte
	for s, item := range b.containerItems {
		if item.Stack.Count > 0 {
			slots = append(slots, s)
		}
	}
	b.mu.Unlock()

	if len(slots) == 0 {
		b.reply(fmt.Sprintf("Container at (%d, %d, %d) is empty.", pos.X(), pos.Y(), pos.Z()))
		return
	}

	sort.Slice(slots, func(i, j int) bool { return slots[i] < slots[j] })

	var itemsSummary []string
	b.mu.Lock()
	for _, s := range slots {
		it := b.containerItems[s]
		name := b.itemNameLocked(it.Stack.ItemType.NetworkID)
		itemsSummary = append(itemsSummary, fmt.Sprintf("Slot %d: %dx %s", s, it.Stack.Count, name))
		if len(itemsSummary) >= 10 {
			remaining := len(slots) - 10
			if remaining > 0 {
				itemsSummary = append(itemsSummary, fmt.Sprintf("...and %d more slot(s)", remaining))
			}
			break
		}
	}
	b.mu.Unlock()

	b.reply(fmt.Sprintf("Container at (%d, %d, %d) has %d item(s):\n%s", pos.X(), pos.Y(), pos.Z(), len(slots), strings.Join(itemsSummary, "\n")))
}


func (b *Bot) openContainerCmd(p []string) {
	b.mu.Lock()
	c := b.conn
	b.mu.Unlock()
	if c == nil {
		b.reply("Cannot open container: bot is not connected.")
		return
	}

	pos, _, err := b.parseContainerPos(p)
	if err != nil {
		b.reply("Usage: open [x y z] or open front")
		return
	}

	b.invMu.Lock()
	defer b.invMu.Unlock()

	b.mu.Lock()
	if b.containerActive && b.containerWindowID != 0 {
		oldWID := b.containerWindowID
		b.mu.Unlock()
		b.closeBlockContainer(c, oldWID)
		time.Sleep(50 * time.Millisecond)
	} else {
		b.mu.Unlock()
	}

	wID, err := b.openBlockContainer(c, pos)
	if err != nil {
		b.reply(fmt.Sprintf("Failed to open container at (%d, %d, %d): %s", pos.X(), pos.Y(), pos.Z(), err.Error()))
		return
	}

	b.reply(fmt.Sprintf("Opened container at (%d, %d, %d) [WindowID=%d]. Send 'close' when done.", pos.X(), pos.Y(), pos.Z(), wID))
}

func (b *Bot) closeContainerCmd(p []string) {
	b.mu.Lock()
	c := b.conn
	active := b.containerActive
	wID := b.containerWindowID
	b.mu.Unlock()
	if c == nil {
		b.reply("Cannot close container: bot is not connected.")
		return
	}

	if !active || wID == 0 {
		b.reply("No block container is currently open.")
		return
	}

	b.invMu.Lock()
	defer b.invMu.Unlock()

	b.closeBlockContainer(c, wID)
	b.reply(fmt.Sprintf("Closed container [WindowID=%d].", wID))
}

// dropAllNow drops all non-empty inventory slots at once using Method 1 (First-Person In-World).
// If verbose is true, it replies to chat with the result. If false, it logs silently to console.
// Returns the number of dropped slots.
