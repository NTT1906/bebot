package bot

import (
	"fmt"
	"strings"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

func (b *Bot) setPathContinue(cont bool, target protocol.BlockPos, playerName string) {
	b.mu.Lock()
	b.pathContinue = cont
	b.pathContinueWaiting = false
	b.pathContinueTarget = target
	b.pathContinuePlayer = playerName
	b.pathContinueRetryTick = 0
	b.pathContinueStuckSent = false
	b.mu.Unlock()
}

// gotoHere navigates to the command sender's current position if they are within render distance.
func (b *Bot) gotoHere(cont bool) {
	b.mu.Lock()
	sender := cleanChatName(strings.TrimSpace(b.commandSender))
	fromConsole := b.fromConsole
	b.mu.Unlock()

	if sender == "" || fromConsole {
		b.reply("[Bebot] 'goto here' requires an in-game player sender.")
		return
	}

	pEntry, found := b.resolvePlayer(sender)
	if !found || pEntry.id == 0 || !pEntry.hasLocation {
		b.reply(fmt.Sprintf("[Bebot] Failed: %s is not in render distance.", sender))
		return
	}

	targetPos := vec3ToBlockPos(pEntry.position)
	displayName := pEntry.name
	if displayName == "" {
		displayName = sender
	}
	contName := ""
	if cont {
		contName = displayName
	}
	b.setPathContinue(cont, targetPos, contName)
	go b.startPath(targetPos, displayName)
}

// gotoPlayer locates an online player and pathfinds to their position.
func (b *Bot) gotoPlayer(targetName string) {
	b.gotoPlayerWithContinue(targetName, false)
}

func (b *Bot) gotoPlayerWithContinue(targetName string, cont bool) {
	cleanName := cleanChatName(strings.TrimSpace(targetName))
	if cleanName == "" {
		b.reply("Usage: goto <player>")
		return
	}

	if b.matchesIdentifier(cleanName) || strings.EqualFold(cleanChatName(b.botName), cleanName) {
		b.reply("Cannot pathfind to myself!")
		return
	}

	pEntry, found := b.resolvePlayer(cleanName)
	if !found {
		b.reply(fmt.Sprintf("Player '%s' not found or offline.", cleanName))
		return
	}

	if !pEntry.hasLocation && pEntry.id == 0 {
		b.reply(fmt.Sprintf("Player '%s' location is currently unknown.", cleanName))
		return
	}

	targetPos := vec3ToBlockPos(pEntry.position)
	displayName := pEntry.name
	if displayName == "" {
		displayName = cleanName
	}

	b.setPathContinue(cont, targetPos, displayName)
	go b.startPath(targetPos, displayName)
}
