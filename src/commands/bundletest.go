package commands

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// BundleTestCmd handles 'bundletest <x y z> [attempts] | <ax ay az bx by bz> [attempts] | stop'.
func BundleTestCmd(api BotAPI, args []string) {
	if len(args) >= 1 && strings.EqualFold(args[0], "stop") {
		api.StopBundleTest()
		api.Reply("Bundle test stopped.")
		return
	}

	var posA, posB protocol.BlockPos
	attempts := 50

	if len(args) == 3 || len(args) == 4 {
		coords := make([]int32, 3)
		for i := 0; i < 3; i++ {
			v, err := strconv.Atoi(args[i])
			if err != nil {
				api.Reply(fmt.Sprintf("Invalid coordinate %q: %v", args[i], err))
				return
			}
			coords[i] = int32(v)
		}
		posA = protocol.BlockPos{coords[0], coords[1], coords[2]}
		posB = posA
		if len(args) == 4 {
			if v, err := strconv.Atoi(args[3]); err == nil && v > 0 {
				attempts = v
			}
		}
	} else if len(args) >= 6 {
		coords := make([]int32, 6)
		for i := 0; i < 6; i++ {
			v, err := strconv.Atoi(args[i])
			if err != nil {
				api.Reply(fmt.Sprintf("Invalid coordinate %q: %v", args[i], err))
				return
			}
			coords[i] = int32(v)
		}
		posA = protocol.BlockPos{coords[0], coords[1], coords[2]}
		posB = protocol.BlockPos{coords[3], coords[4], coords[5]}
		if len(args) >= 7 {
			if v, err := strconv.Atoi(args[6]); err == nil && v > 0 {
				attempts = v
			}
		}
	} else {
		api.Reply("Usage: bundletest <x> <y> <z> [attempts]  or  bundletest <ax> <ay> <az> <bx> <by> <bz> [attempts]  |  bundletest stop")
		return
	}

	api.StartBundleTest(posA, posB, attempts)
}
