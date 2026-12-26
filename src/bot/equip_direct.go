package bot

import (
	"time"

	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// openPlayerInventoryDirect sends Interact(OpenInventory) with the bot's own
// EntityRuntimeID and waits for the server's ContainerOpen WindowID.
func (b *Bot) openPlayerInventoryDirect(c *minecraft.Conn) (byte, bool) {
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

	if err := c.WritePacket(&packet.Interact{
		ActionType:            packet.InteractActionOpenInventory,
		TargetEntityRuntimeID: entityID,
	}); err != nil {
		return 0, false
	}
	_ = c.Flush()

	if openCh != nil {
		select {
		case <-openCh:
		case <-time.After(500 * time.Millisecond):
			return 0, false
		}
	} else {
		time.Sleep(50 * time.Millisecond)
	}

	b.mu.Lock()
	wID := b.containerWindowID
	active := b.containerActive
	b.mu.Unlock()
	if !active || wID == 0 {
		return 0, false
	}
	return wID, true
}

// moveInventoryToEquipDirect equips an item directly into ContainerArmor or
// ContainerOffhand via ItemStackRequest after opening the player inventory with
// TargetEntityRuntimeID=b.entityID and receiving ContainerOpen.
func (b *Bot) moveInventoryToEquipDirect(c *minecraft.Conn, invSlot int, invItem protocol.ItemInstance, dstContainer byte, dstSlot byte, dstItem protocol.ItemInstance) bool {
	if invItem.StackNetworkID == 0 || invSlot < 0 || invSlot >= 36 {
		return false
	}

	wID, opened := b.openPlayerInventoryDirect(c)
	if !opened {
		return false
	}
	defer b.closeInventory(c, wID)

	srcContainer := byte(protocol.ContainerHotBar)
	if invSlot >= 9 {
		srcContainer = protocol.ContainerInventory
	}
	srcInfo := stackReqSlotInfo(srcContainer, byte(invSlot), invItem.StackNetworkID)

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
}
