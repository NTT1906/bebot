package bot

import (
	"fmt"
	"strconv"
	"strings"

	"bebot/src/config"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

const defaultEatMaxTicks = 36

// eatCmd handles: eat [slot 0-8 | stop | off]
func (b *Bot) eatCmd(args []string) {
	if len(args) > 0 {
		arg0 := strings.ToLower(args[0])
		if arg0 == "stop" || arg0 == "off" || arg0 == "cancel" {
			b.stopEatCmd()
			return
		}
		slot, err := strconv.Atoi(args[0])
		if err != nil || slot < 0 || slot > 8 {
			b.reply("Usage: eat [slot 0-8 | stop]")
			return
		}
		b.selectHotbarQuiet(byte(slot))
	}

	b.mu.Lock()
	c := b.conn
	if c == nil {
		b.mu.Unlock()
		b.reply("Not connected.")
		return
	}
	slot := b.hotbarSlot
	held := b.heldItem
	eyePos := b.pos
	b.eating = true
	b.eatTicks = 0
	b.eatMaxTicks = defaultEatMaxTicks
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

	b.reply(fmt.Sprintf("Started eating from hotbar slot %d (~%.1fs).", slot, float64(defaultEatMaxTicks)/20.0))
}

// stopEatCmd cancels an in-progress eat action.
func (b *Bot) stopEatCmd() {
	b.mu.Lock()
	wasEating := b.eating
	b.eating = false
	b.eatTicks = 0
	c := b.conn
	slot := b.hotbarSlot
	held := b.heldItem
	pos := b.pos
	b.mu.Unlock()

	if !wasEating {
		b.reply("Not currently eating.")
		return
	}
	if c != nil {
		_ = c.WritePacket(&packet.InventoryTransaction{
			TransactionData: &protocol.ReleaseItemTransactionData{
				ActionType:   protocol.ReleaseItemActionRelease,
				HotBarSlot:   int32(slot),
				HeldItem:     held,
				HeadPosition: pos,
			},
		})
	}
	b.reply("Stopped eating.")
}

func (b *Bot) tickEat(c *packet.PlayerAuthInput) {
	_ = c
	b.mu.Lock()
	if b.autoEatCooldownTicks > 0 {
		b.autoEatCooldownTicks--
	}
	if !b.eating {
		shouldAutoEat := config.RuleAutoEatOn(b.cfg) && b.hungerKnown && b.hunger < 18.0 && b.autoEatCooldownTicks == 0 && !b.isDead && b.gameMode != 1
		b.mu.Unlock()
		if shouldAutoEat {
			go b.checkAutoEat()
		}
		return
	}
	b.eatTicks++
	maxTicks := b.eatMaxTicks
	if maxTicks <= 0 {
		maxTicks = defaultEatMaxTicks
	}
	if b.eatTicks < maxTicks {
		b.mu.Unlock()
		return
	}
	b.eating = false
	b.eatTicks = 0
	conn := b.conn
	slot := b.hotbarSlot
	held := b.heldItem
	pos := b.pos
	b.mu.Unlock()

	if conn != nil {
		_ = conn.WritePacket(&packet.InventoryTransaction{
			TransactionData: &protocol.ReleaseItemTransactionData{
				ActionType:   protocol.ReleaseItemActionConsume,
				HotBarSlot:   int32(slot),
				HeldItem:     held,
				HeadPosition: pos,
			},
		})
	}
}
