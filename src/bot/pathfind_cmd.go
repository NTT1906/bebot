package bot

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// gotoCmd handles 'goto' and 'pathfind' commands.
// Syntax:
//
//	goto <x y z> [continue]       - pathfinds to coordinates
//	goto <player|here> [continue] - pathfinds to player or sender's current position
//	goto stop                     - stops active pathfinding
func (b *Bot) gotoCmd(args []string) {
	if len(args) == 0 {
		b.reply("Usage: goto <x y z> [true] | goto <player|here> [true] | goto stop")
		return
	}

	arg0 := strings.ToLower(args[0])
	if arg0 == "stop" || arg0 == "cancel" || arg0 == "clear" || arg0 == "off" {
		b.stopPathCmd()
		return
	}

	// Check optional trailing <continue: true|false>
	cont := false
	if len(args) == 2 {
		if bVal, ok := parseOptionalBoolArg(args[1]); ok {
			cont = bVal
			args = args[:1]
		}
	} else if len(args) >= 4 {
		if bVal, ok := parseOptionalBoolArg(args[3]); ok {
			cont = bVal
			args = args[:3]
		}
	}

	if len(args) == 1 {
		if strings.EqualFold(args[0], "here") {
			b.gotoHere(cont)
			return
		}
		b.gotoPlayerWithContinue(args[0], cont)
		return
	}

	if len(args) >= 3 {
		xStr := strings.TrimSuffix(args[0], ",")
		yStr := strings.TrimSuffix(args[1], ",")
		zStr := strings.TrimSuffix(args[2], ",")

		x, errX := strconv.ParseFloat(xStr, 64)
		y, errY := strconv.ParseFloat(yStr, 64)
		z, errZ := strconv.ParseFloat(zStr, 64)

		if errX != nil || errY != nil || errZ != nil {
			b.reply("Usage: goto <x y z> [true] | goto <player|here> [true]")
			return
		}

		targetPos := protocol.BlockPos{
			int32(math.Floor(x)),
			int32(math.Floor(y)),
			int32(math.Floor(z)),
		}
		b.setPathContinue(cont, targetPos, "")
		go b.startPath(targetPos, "")
		return
	}

	b.reply("Usage: goto <x y z> [true] | goto <player|here> [true]")
}

func parseOptionalBoolArg(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "on", "1", "yes", "continue":
		return true, true
	case "false", "off", "0", "no":
		return false, true
	default:
		return false, false
	}
}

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

// stopPathCmd stops pathfinding and replies to user.
func (b *Bot) stopPathCmd() {
	if b.stopPath() {
		b.reply("[Bebot] Path navigation stopped.")
	} else {
		b.reply("[Bebot] No active path to stop.")
	}
}
