package bot

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"bebot/src/config"

	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

func (b *Bot) dropSlotTx(c *minecraft.Conn, slot int, oldItem protocol.ItemInstance, count uint16, sourceFlags uint32) bool {
	newItem := oldItem
	droppedItem := oldItem
	droppedItem.Stack.Count = count
	if oldItem.Stack.Count > count {
		newItem.Stack.Count -= count
	} else {
		newItem = protocol.ItemInstance{}
	}

	tx := &packet.InventoryTransaction{
		Actions: []protocol.InventoryAction{
			{
				SourceType:    protocol.InventoryActionSourceContainer,
				WindowID:      protocol.Option(int8(protocol.WindowIDInventory)),
				InventorySlot: uint32(slot),
				OldItem:       oldItem,
				NewItem:       newItem,
			},
			{
				SourceType:    protocol.InventoryActionSourceWorld,
				SourceFlags:   protocol.Option(sourceFlags),
				InventorySlot: 0,
				OldItem:       protocol.ItemInstance{},
				NewItem:       droppedItem,
			},
		},
		TransactionData: &protocol.NormalTransactionData{},
	}
	if err := c.WritePacket(tx); err != nil {
		log.Printf("bebot: dropSlotTx slot %d write failed: %v\n", slot, err)
		return false
	}
	_ = c.Flush()
	return true
}


func (b *Bot) dropMethodFromConfig() int {
	b.mu.Lock()
	mode := config.DropItemMode(b.cfg)
	b.mu.Unlock()
	if mode == "legacy" {
		return DropMethodFirstPerson
	}
	return DropMethodDirectStack
}

func (b *Bot) dropSlots(start, count, requested, method int, random, each bool) {
	b.invMu.Lock()
	defer b.invMu.Unlock()
	b.mu.Lock()
	c := b.conn
	type dropRequest struct {
		slot  int
		item  protocol.ItemInstance
		count uint16
	}
	drops := make([]dropRequest, 0, count)
	for slot := start; slot < start+count && slot < len(b.inventory); slot++ {
		item := b.inventory[slot]
		if item.Stack.Count == 0 {
			continue
		}
		dropCount := int(item.Stack.Count)
		if requested > 0 {
			cnt := requested
			if cnt > dropCount {
				cnt = dropCount
			}
			dropCount = cnt
		}
		drops = append(drops, dropRequest{slot: slot, item: item, count: uint16(dropCount)})
	}
	b.mu.Unlock()
	if c == nil {
		b.reply("Cannot drop items: bot is not connected.")
		return
	}
	if len(drops) == 0 {
		b.reply("No items found to drop.")
		return
	}

	modeStr := "eye direction"
	if random {
		modeStr = "random scatter"
	}
	seqStr := ""
	if each {
		seqStr = " sequentially"
	}

	if method == DropMethodCursor {
		// Method 2: Cursor drag & drop (Take to cursor #59, then Drop from cursor #59 via ItemStackRequest).
		// Automatically opens inventory screen if not already active and closes it when done.
		wID, opened := b.openInventory(c)
		if opened {
			defer b.closeInventory(c, wID)
		}

		sourceFlags := uint32(0)
		if random {
			sourceFlags = 1
		}

		// Try batching all drops into a single atomic ItemStackRequest if multiple slots, not 'each', and counts <= 64
		canBatch := len(drops) > 1 && !each
		for _, drop := range drops {
			if drop.count > 64 {
				canBatch = false
				break
			}
		}

		if canBatch {
			var batchActions []protocol.StackRequestAction
			for _, drop := range drops {
				candidates := playerSlotCandidates(drop.slot)
				if len(candidates) == 0 {
					continue
				}
				cand := candidates[0]
				fromSlot := stackReqSlotInfo(cand.container, cand.slot, drop.item.StackNetworkID)
				cursorEmpty := stackReqSlotInfo(protocol.ContainerCursor, 0, 0)
				cursorFull := stackReqSlotInfo(protocol.ContainerCursor, 0, drop.item.StackNetworkID)
				take := &protocol.TakeStackRequestAction{}
				take.Count = byte(drop.count)
				take.Source = fromSlot
				take.Destination = cursorEmpty
				dropAction := &protocol.DropStackRequestAction{
					Count:    byte(drop.count),
					Source:   cursorFull,
					Randomly: random,
				}
				batchActions = append(batchActions, take, dropAction)
			}
			if len(batchActions) > 0 {
				ok, status := b.sendItemStackRequest(c, batchActions)
				if ok {
					b.mu.Lock()
					for _, drop := range drops {
						if b.inventory[drop.slot].Stack.Count > drop.count {
							b.inventory[drop.slot].Stack.Count -= drop.count
						} else {
							b.inventory[drop.slot] = protocol.ItemInstance{}
						}
						if byte(drop.slot) == b.hotbarSlot {
							b.heldItem = b.inventory[drop.slot]
						}
					}
					b.mu.Unlock()
					b.sendHeldItem(c)
					b.reply(fmt.Sprintf("Dropped items from %d slot(s) [cursor batch, %s].", len(drops), modeStr))
					return
				}
				log.Printf("bebot: batch drop2 failed: status=%d (%s), falling back to slot-by-slot\n", status, stackStatusName(status))
			}
		}

		slotDelay := 10 * time.Millisecond
		if each {
			slotDelay = 50 * time.Millisecond
		}

		var droppedSlots []dropRequest
		var lastStatus uint8
		for _, drop := range drops {
			candidates := playerSlotCandidates(drop.slot)
			if len(candidates) == 0 {
				continue
			}
			rem := drop.count
			slotSuccess := true
			for rem > 0 {
				cnt := rem
				if cnt > 64 {
					cnt = 64
				}
				rem -= cnt

				b.mu.Lock()
				curItem := b.inventory[drop.slot]
				b.mu.Unlock()
				if curItem.Stack.Count == 0 {
					break
				}

				cursorEmpty := stackReqSlotInfo(protocol.ContainerCursor, 0, 0)
				cursorFull := stackReqSlotInfo(protocol.ContainerCursor, 0, curItem.StackNetworkID)

				ok := false
				for candIdx, cand := range candidates {
					fromSlot := stackReqSlotInfo(cand.container, cand.slot, curItem.StackNetworkID)
					take := &protocol.TakeStackRequestAction{}
					take.Count = byte(cnt)
					take.Source = fromSlot
					take.Destination = cursorEmpty
					dropAction := &protocol.DropStackRequestAction{
						Count:    byte(cnt),
						Source:   cursorFull,
						Randomly: random,
					}

					candOk, status := b.sendItemStackRequest(c, []protocol.StackRequestAction{take, dropAction})
					lastStatus = status
					if candOk {
						ok = true
						if candIdx > 0 {
							log.Printf("bebot: drop2 slot %d succeeded via container=%d slot=%d\n", drop.slot, cand.container, cand.slot)
						}
						break
					}
					if status == protocol.ItemStackResponseStatusFailedToValidateDstSlot {
						// ContainerCursor is not active on this screen validator (status 50).
						// Try direct drop from source slot via ItemStackRequest.
						directDrop := &protocol.DropStackRequestAction{
							Count:    byte(cnt),
							Source:   fromSlot,
							Randomly: random,
						}
						candOk, status = b.sendItemStackRequest(c, []protocol.StackRequestAction{directDrop})
						lastStatus = status
						if candOk {
							ok = true
							break
						}
					}
					log.Printf("bebot: drop2 slot %d cand (c=%d s=%d) failed: status=%d (%s)\n",
						drop.slot, cand.container, cand.slot, status, stackStatusName(status))
				}
				if !ok {
					// If BDS rejects ItemStackRequest on storage slots outside hotbar (e.g. ScreenHandlerHUD lacks ContainerInventory mapping),
					// complete the drop seamlessly via first-person inventory transaction so no items are left behind.
					log.Printf("bebot: drop2 slot %d: all ItemStackRequest candidates failed (last status=%d %s), completing drop via inventory transaction\n",
						drop.slot, lastStatus, stackStatusName(lastStatus))
					if b.dropSlotTx(c, drop.slot, curItem, cnt, sourceFlags) {
						ok = true
					}
				}
				if !ok {
					log.Printf("bebot: drop2 slot %d failed: status=%d (%s)\n", drop.slot, lastStatus, stackStatusName(lastStatus))
					slotSuccess = false
					break
				}
				time.Sleep(slotDelay)
			}
			if !slotSuccess {
				continue
			}

			b.mu.Lock()
			if b.inventory[drop.slot].Stack.Count > drop.count {
				b.inventory[drop.slot].Stack.Count -= drop.count
			} else {
				b.inventory[drop.slot] = protocol.ItemInstance{}
			}
			if byte(drop.slot) == b.hotbarSlot {
				b.heldItem = b.inventory[drop.slot]
			}
			b.mu.Unlock()
			droppedSlots = append(droppedSlots, drop)
		}
		b.sendHeldItem(c)
		if len(droppedSlots) == 0 {
			b.reply(fmt.Sprintf("Drop request failed: %s", stackStatusName(lastStatus)))
			return
		}
		b.reply(fmt.Sprintf("Dropped items from %d slot(s)%s [cursor drag & drop, %s].", len(droppedSlots), seqStr, modeStr))
		return
	}

	if method == DropMethodDirectStack {
		// Method 3: Direct Slot Drop via ItemStackRequest (DropStackRequestAction directly on source slot).
		// Automatically opens inventory screen if not already active and closes it when done.
		wID, opened := b.openInventory(c)
		if opened {
			defer b.closeInventory(c, wID)
		}

		sourceFlags := uint32(0)
		if random {
			sourceFlags = 1
		}

		// Try batching all drops in a single ItemStackRequest if multiple slots, not 'each', and all <= 64
		canBatch := len(drops) > 1 && !each
		for _, drop := range drops {
			if drop.count > 64 {
				canBatch = false
				break
			}
		}

		if canBatch {
			var batchActions []protocol.StackRequestAction
			for _, drop := range drops {
				container, slotIn, ok := playerSlotContainer(drop.slot)
				if !ok {
					continue
				}
				batchActions = append(batchActions, &protocol.DropStackRequestAction{
					Count:    byte(drop.count),
					Source:   stackReqSlotInfo(container, slotIn, drop.item.StackNetworkID),
					Randomly: random,
				})
			}
			if len(batchActions) > 0 {
				ok, status := b.sendItemStackRequest(c, batchActions)
				if ok {
					b.mu.Lock()
					for _, drop := range drops {
						if b.inventory[drop.slot].Stack.Count > drop.count {
							b.inventory[drop.slot].Stack.Count -= drop.count
						} else {
							b.inventory[drop.slot] = protocol.ItemInstance{}
						}
						if byte(drop.slot) == b.hotbarSlot {
							b.heldItem = b.inventory[drop.slot]
						}
					}
					b.mu.Unlock()
					b.sendHeldItem(c)
					b.reply(fmt.Sprintf("Dropped items from %d slot(s) [direct stack batch, %s].", len(drops), modeStr))
					return
				}
				log.Printf("bebot: batch drop3 failed: status=%d (%s), falling back to slot-by-slot\n", status, stackStatusName(status))
			}
		}

		slotDelay := 10 * time.Millisecond
		if each {
			slotDelay = 50 * time.Millisecond
		}

		// Slot-by-slot execution (for single slot, count > 64, or fallback from batch)
		var droppedSlots []dropRequest
		var lastStatus uint8
		for _, drop := range drops {
			candidates := playerSlotCandidates(drop.slot)
			if len(candidates) == 0 {
				continue
			}
			rem := drop.count
			slotSuccess := true
			for rem > 0 {
				cnt := rem
				if cnt > 64 {
					cnt = 64
				}
				rem -= cnt

				b.mu.Lock()
				curItem := b.inventory[drop.slot]
				b.mu.Unlock()
				if curItem.Stack.Count == 0 {
					break
				}

				ok := false
				for candIdx, cand := range candidates {
					fromSlot := stackReqSlotInfo(cand.container, cand.slot, curItem.StackNetworkID)
					dropAction := &protocol.DropStackRequestAction{
						Count:    byte(cnt),
						Source:   fromSlot,
						Randomly: random,
					}
					candOk, status := b.sendItemStackRequest(c, []protocol.StackRequestAction{dropAction})
					lastStatus = status
					if candOk {
						ok = true
						if candIdx > 0 {
							log.Printf("bebot: drop3 slot %d succeeded via container=%d slot=%d\n", drop.slot, cand.container, cand.slot)
						}
						break
					}
					log.Printf("bebot: drop3 slot %d cand (c=%d s=%d) failed: status=%d (%s)\n",
						drop.slot, cand.container, cand.slot, status, stackStatusName(status))
				}

				if !ok {
					// If BDS rejects ItemStackRequest on storage slots outside hotbar,
					// complete the drop seamlessly via first-person inventory transaction so no items are left behind.
					log.Printf("bebot: drop3 slot %d: all ItemStackRequest candidates failed (last status=%d %s), completing drop via inventory transaction\n",
						drop.slot, lastStatus, stackStatusName(lastStatus))
					if b.dropSlotTx(c, drop.slot, curItem, cnt, sourceFlags) {
						ok = true
					}
				}
				if !ok {
					log.Printf("bebot: drop3 slot %d failed: status=%d (%s)\n", drop.slot, lastStatus, stackStatusName(lastStatus))
					slotSuccess = false
					break
				}
				time.Sleep(slotDelay)
			}
			if !slotSuccess {
				continue
			}

			b.mu.Lock()
			if b.inventory[drop.slot].Stack.Count > drop.count {
				b.inventory[drop.slot].Stack.Count -= drop.count
			} else {
				b.inventory[drop.slot] = protocol.ItemInstance{}
			}
			if byte(drop.slot) == b.hotbarSlot {
				b.heldItem = b.inventory[drop.slot]
			}
			b.mu.Unlock()
			droppedSlots = append(droppedSlots, drop)
		}
		b.sendHeldItem(c)
		if len(droppedSlots) == 0 {
			b.reply(fmt.Sprintf("Drop request failed: %s", stackStatusName(lastStatus)))
			return
		}
		b.reply(fmt.Sprintf("Dropped items from %d slot(s)%s [direct stack request, %s].", len(droppedSlots), seqStr, modeStr))
		return
	}

	// Method 1: Direct First-Person World Drop (packet.InventoryTransaction):
	// Natively drops any inventory slot (including bundles) into the world.
	// Coalesced into a single network flush without needing open container screens.
	// SourceFlags: 0 = NoFlag (drops forward in eye/look direction), 1 = WorldInteractionRandom (scatters randomly).
	sourceFlags := uint32(0)
	if random {
		sourceFlags = 1
	}

	var droppedSlots []dropRequest
	for _, drop := range drops {
		oldItem := drop.item
		newItem := oldItem
		droppedItem := oldItem
		droppedItem.Stack.Count = drop.count
		if oldItem.Stack.Count > drop.count {
			newItem.Stack.Count -= drop.count
		} else {
			newItem = protocol.ItemInstance{}
		}

		tx := &packet.InventoryTransaction{
			Actions: []protocol.InventoryAction{
				{
					SourceType:    protocol.InventoryActionSourceContainer,
					WindowID:      protocol.Option(int8(protocol.WindowIDInventory)),
					InventorySlot: uint32(drop.slot),
					OldItem:       oldItem,
					NewItem:       newItem,
				},
				{
					SourceType:    protocol.InventoryActionSourceWorld,
					SourceFlags:   protocol.Option(sourceFlags),
					InventorySlot: 0,
					OldItem:       protocol.ItemInstance{},
					NewItem:       droppedItem,
				},
			},
			TransactionData: &protocol.NormalTransactionData{},
		}
		if err := c.WritePacket(tx); err != nil {
			log.Printf("bebot: drop slot %d write failed: %v\n", drop.slot, err)
			continue
		}
		droppedSlots = append(droppedSlots, drop)

		if each {
			_ = c.Flush()
			b.mu.Lock()
			if b.inventory[drop.slot].Stack.Count > drop.count {
				b.inventory[drop.slot].Stack.Count -= drop.count
			} else {
				b.inventory[drop.slot] = protocol.ItemInstance{}
			}
			if byte(drop.slot) == b.hotbarSlot {
				b.heldItem = b.inventory[drop.slot]
			}
			b.mu.Unlock()
			b.sendHeldItem(c)
			time.Sleep(50 * time.Millisecond)
		}
	}

	if len(droppedSlots) == 0 {
		b.reply("No valid items to drop.")
		return
	}

	if !each {
		_ = c.Flush()
		b.mu.Lock()
		for _, drop := range droppedSlots {
			if b.inventory[drop.slot].Stack.Count > drop.count {
				b.inventory[drop.slot].Stack.Count -= drop.count
			} else {
				b.inventory[drop.slot] = protocol.ItemInstance{}
			}
			if byte(drop.slot) == b.hotbarSlot {
				b.heldItem = b.inventory[drop.slot]
			}
		}
		b.mu.Unlock()
		b.sendHeldItem(c)
	}

	b.reply(fmt.Sprintf("Dropped items from %d slot(s)%s [direct first-person, %s].", len(droppedSlots), seqStr, modeStr))
}


func (b *Bot) dropAllNow(random bool, verbose bool) int {
	b.invMu.Lock()
	defer b.invMu.Unlock()

	b.mu.Lock()
	c := b.conn
	if c == nil {
		b.mu.Unlock()
		return 0
	}

	type dropInfo struct {
		slot  int
		item  protocol.ItemInstance
		count uint16
	}
	var drops []dropInfo
	for slot, item := range b.inventory {
		if item.Stack.Count > 0 {
			drops = append(drops, dropInfo{
				slot:  slot,
				item:  item,
				count: item.Stack.Count,
			})
		}
	}
	b.mu.Unlock()

	if len(drops) == 0 {
		if verbose {
			b.reply("No items found to drop.")
		}
		return 0
	}

	sourceFlags := uint32(0)
	if random {
		sourceFlags = 1
	}

	var droppedSlots []dropInfo
	for _, drop := range drops {
		oldItem := drop.item
		newItem := protocol.ItemInstance{}
		droppedItem := oldItem
		droppedItem.Stack.Count = drop.count

		tx := &packet.InventoryTransaction{
			Actions: []protocol.InventoryAction{
				{
					SourceType:    protocol.InventoryActionSourceContainer,
					WindowID:      protocol.Option(int8(protocol.WindowIDInventory)),
					InventorySlot: uint32(drop.slot),
					OldItem:       oldItem,
					NewItem:       newItem,
				},
				{
					SourceType:    protocol.InventoryActionSourceWorld,
					SourceFlags:   protocol.Option(sourceFlags),
					InventorySlot: 0,
					OldItem:       protocol.ItemInstance{},
					NewItem:       droppedItem,
				},
			},
			TransactionData: &protocol.NormalTransactionData{},
		}
		if err := c.WritePacket(tx); err != nil {
			log.Printf("bebot: drop slot %d write failed: %v\n", drop.slot, err)
			continue
		}
		droppedSlots = append(droppedSlots, drop)
	}

	if len(droppedSlots) == 0 {
		return 0
	}

	_ = c.Flush()

	b.mu.Lock()
	for _, drop := range droppedSlots {
		if drop.slot < len(b.inventory) {
			b.inventory[drop.slot] = protocol.ItemInstance{}
			if byte(drop.slot) == b.hotbarSlot {
				b.heldItem = protocol.ItemInstance{}
			}
		}
	}
	b.mu.Unlock()
	b.sendHeldItem(c)

	if verbose {
		modeStr := "eye direction"
		if random {
			modeStr = "random scatter"
		}
		b.reply(fmt.Sprintf("Dropped items from %d slot(s) [direct first-person, %s].", len(droppedSlots), modeStr))
	} else {
		log.Printf("bebot: droploop dropped items from %d slot(s) (random=%v)\n", len(droppedSlots), random)
	}
	return len(droppedSlots)
}

// dropEquipSlots drops any equipped armor (WindowIDArmour 0..3) and offhand (WindowIDOffHand 0).
func (b *Bot) dropEquipSlots(method int, random bool) {
	b.invMu.Lock()
	defer b.invMu.Unlock()

	b.mu.Lock()
	c := b.conn
	armor := b.armor
	offhand := b.offhand
	b.mu.Unlock()
	if c == nil {
		return
	}

	type equipDrop struct {
		windowID  int8
		container byte
		slot      byte
		item      protocol.ItemInstance
	}
	var targets []equipDrop
	for i := 0; i < 4; i++ {
		if armor[i].Stack.Count > 0 {
			targets = append(targets, equipDrop{
				windowID:  int8(protocol.WindowIDArmour),
				container: protocol.ContainerArmor,
				slot:      byte(i),
				item:      armor[i],
			})
		}
	}
	if offhand.Stack.Count > 0 {
		targets = append(targets, equipDrop{
			windowID:  int8(protocol.WindowIDOffHand),
			container: protocol.ContainerOffhand,
			slot:      0,
			item:      offhand,
		})
	}
	if len(targets) == 0 {
		return
	}

	sourceFlags := uint32(0)
	if random {
		sourceFlags = 1
	}

	if method == DropMethodDirectStack || method == DropMethodCursor {
		wID, opened := b.openInventory(c)
		if opened {
			defer b.closeInventory(c, wID)
		}
	}

	dropped := 0
	for _, t := range targets {
		ok := false
		if method == DropMethodDirectStack || method == DropMethodCursor {
			cnt := t.item.Stack.Count
			if cnt > 255 {
				cnt = 255
			}
			srcSlot := t.slot
			if t.container == protocol.ContainerOffhand {
				srcSlot = 1
			}
			dropAct := &protocol.DropStackRequestAction{
				Count:    byte(cnt),
				Source:   stackReqSlotInfo(t.container, srcSlot, t.item.StackNetworkID),
				Randomly: random,
			}
			if reqOK, _ := b.sendItemStackRequest(c, []protocol.StackRequestAction{dropAct}); reqOK {
				ok = true
			} else if t.container == protocol.ContainerOffhand {
				dropAct.Source = stackReqSlotInfo(t.container, 0, t.item.StackNetworkID)
				if reqOK2, _ := b.sendItemStackRequest(c, []protocol.StackRequestAction{dropAct}); reqOK2 {
					ok = true
				}
			}
		}
		if !ok {
			tx := &packet.InventoryTransaction{
				Actions: []protocol.InventoryAction{
					{
						SourceType:    protocol.InventoryActionSourceContainer,
						WindowID:      protocol.Option(t.windowID),
						InventorySlot: uint32(t.slot),
						OldItem:       t.item,
						NewItem:       protocol.ItemInstance{},
					},
					{
						SourceType:    protocol.InventoryActionSourceWorld,
						SourceFlags:   protocol.Option(sourceFlags),
						InventorySlot: 0,
						OldItem:       protocol.ItemInstance{},
						NewItem:       t.item,
					},
				},
				TransactionData: &protocol.NormalTransactionData{},
			}
			if err := c.WritePacket(tx); err == nil {
				ok = true
			}
		}
		if ok {
			dropped++
			b.mu.Lock()
			if t.container == protocol.ContainerArmor && t.slot < 4 {
				b.armor[t.slot] = protocol.ItemInstance{}
			} else if t.container == protocol.ContainerOffhand {
				b.offhand = protocol.ItemInstance{}
			}
			b.mu.Unlock()
		}
	}
	if dropped > 0 {
		_ = c.Flush()
		b.reply(fmt.Sprintf("Dropped %d equipped armor/offhand item(s).", dropped))
	}
}

// startDropLoop initiates a continuous inventory drop loop every `ticks` game ticks (default 20gt = 1s).
func (b *Bot) startDropLoop(random bool, ticks int) {
	if ticks <= 0 {
		ticks = 20
	}
	b.stopDropLoop()

	ctx, cancel := context.WithCancel(context.Background())
	b.mu.Lock()
	b.dropLoopActive = true
	b.dropLoopCancel = cancel
	b.dropLoopRandom = random
	b.dropLoopTicks = ticks
	b.mu.Unlock()

	go b.runDropLoop(ctx, random, ticks)

	modeStr := "eye direction"
	if random {
		modeStr = "random direction"
	}
	b.reply(fmt.Sprintf("Drop loop started (%dgt / %.1fs interval, %s). Send 'droploop stop' or 'stopdrop' to cancel.",
		ticks, float64(ticks)*0.05, modeStr))
}

// stopDropLoop cancels any active drop loop. Returns true if a loop was cancelled.
func (b *Bot) stopDropLoop() bool {
	b.mu.Lock()
	active := b.dropLoopActive
	cancel := b.dropLoopCancel
	b.dropLoopActive = false
	b.dropLoopCancel = nil
	b.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	return active
}

func (b *Bot) runDropLoop(ctx context.Context, random bool, ticks int) {
	if ticks <= 0 {
		ticks = 20
	}
	interval := time.Duration(ticks) * 50 * time.Millisecond
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// Initial drop immediately on start if inventory has items
	b.dropAllNow(random, false)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if b.isServerStalled() {
				continue
			}
			b.dropAllNow(random, false)
		}
	}
}

func (b *Bot) dropLoopCmd(p []string) {
	if len(p) >= 2 {
		arg1 := strings.ToLower(p[1])
		if arg1 == "stop" || arg1 == "off" || arg1 == "cancel" || arg1 == "end" {
			if b.stopDropLoop() {
				b.reply("Drop loop stopped.")
			} else {
				b.reply("Drop loop was not running.")
			}
			return
		}
		if arg1 == "status" {
			b.mu.Lock()
			active := b.dropLoopActive
			rnd := b.dropLoopRandom
			ticks := b.dropLoopTicks
			b.mu.Unlock()
			if active {
				mode := "eye direction"
				if rnd {
					mode = "random direction"
				}
				b.reply(fmt.Sprintf("Drop loop is running (%dgt interval, %s). Send 'droploop stop' to stop.", ticks, mode))
			} else {
				b.reply("Drop loop is inactive.")
			}
			return
		}
	}

	random := false
	ticks := 20
	for _, arg := range p[1:] {
		argLower := strings.ToLower(arg)
		if argLower == "random" {
			random = true
		} else if argLower == "eye" || argLower == "front" || argLower == "normal" {
			random = false
		} else if bVal, err := strconv.ParseBool(argLower); err == nil {
			random = bVal
		} else {
			clean := strings.TrimSuffix(strings.TrimSuffix(argLower, "gt"), "ticks")
			if tVal, err := strconv.Atoi(clean); err == nil && tVal > 0 {
				ticks = tVal
			}
		}
	}

	b.startDropLoop(random, ticks)
}

