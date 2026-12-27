package commands

import (
	"math"
	"strconv"
	"strings"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// GotoCmd handles 'goto' and 'pathfind' commands.
func GotoCmd(api BotAPI, args []string) {
	if len(args) == 0 {
		api.Reply("Usage: goto <x y z> [true] | goto <player|here> [true] | goto stop")
		return
	}

	arg0 := strings.ToLower(args[0])
	if arg0 == "stop" || arg0 == "cancel" || arg0 == "clear" || arg0 == "off" {
		StopPathCmd(api, nil)
		return
	}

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
			api.GotoHere(cont)
			return
		}
		api.GotoPlayer(args[0], cont)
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
			api.Reply("Usage: goto <x y z> [true] | goto <player|here> [true]")
			return
		}

		targetPos := protocol.BlockPos{
			int32(math.Floor(x)),
			int32(math.Floor(y)),
			int32(math.Floor(z)),
		}
		api.GotoPos(targetPos, cont)
		return
	}

	api.Reply("Usage: goto <x y z> [true] | goto <player|here> [true]")
}

// StopPathCmd stops pathfinding and replies to the user.
func StopPathCmd(api BotAPI, _ []string) {
	if api.StopPathfind() {
		api.Reply("[Bebot] Path navigation stopped.")
	} else {
		api.Reply("[Bebot] No active path to stop.")
	}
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
