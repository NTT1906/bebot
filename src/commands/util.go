package commands

import (
	"fmt"
	"strings"
)

// NetherCmd converts Overworld coordinates to Nether coordinates (x/8, [y,] z/8).
func NetherCmd(api BotAPI, args []string) {
	var x, y, z float32
	switch len(args) {
	case 2:
		if _, err := fmt.Sscanf(strings.Join(args[0:2], " "), "%f %f", &x, &z); err != nil {
			api.Reply("Usage: nether <x z> or nether <x y z>")
			return
		}
		api.Reply(fmt.Sprintf("Nether: (%.1f, %.1f)", x/8, z/8))
	case 3:
		if _, err := fmt.Sscanf(strings.Join(args[0:3], " "), "%f %f %f", &x, &y, &z); err != nil {
			api.Reply("Usage: nether <x z> or nether <x y z>")
			return
		}
		api.Reply(fmt.Sprintf("Nether: (%.1f, %.1f, %.1f)", x/8, y, z/8))
	default:
		api.Reply("Usage: nether <x z> or nether <x y z>")
	}
}
