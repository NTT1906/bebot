package commands

import (
	"fmt"
	"strconv"
	"strings"
)

// BlockCmd handles "bebot block [lookup|inspect|count|load|unload|status] <args...>".
func BlockCmd(api BotAPI, args []string) {
	if len(args) == 0 {
		api.Reply("Usage: block lookup <name|id> | block inspect <x> <y> <z> | block count | block load | block unload | block status")
		return
	}

	action := strings.ToLower(args[0])
	switch action {
	case "load", "enable", "on":
		PaletteCmd(api, []string{"load"})
	case "unload", "disable", "off", "clear":
		PaletteCmd(api, []string{"unload"})
	case "palette":
		PaletteCmd(api, args[1:])
	case "status", "info":
		PaletteStatus(api)
	case "lookup", "find", "get", "id", "name":
		if len(args) < 2 {
			api.Reply("Usage: block lookup <name|id>")
			return
		}
		loaded, _, _ := api.PaletteStatus()
		if !loaded {
			query := strings.ToLower(args[1])
			if query == "air" || query == "minecraft:air" || query == fmt.Sprintf("%d", api.ActualAirRID()) || query == "0" {
				api.Reply(fmt.Sprintf("[Block] minecraft:air -> RuntimeID: %d (palette unloaded, air preserved)", api.ActualAirRID()))
				return
			}
			api.Reply("[BlockPalette] Palette data is not loaded. Run 'bebot palette load' first.")
			return
		}
		query := args[1]
		if rid, err := strconv.ParseUint(query, 10, 32); err == nil {
			if name, ok := api.ResolveBlockName(uint32(rid)); ok {
				api.Reply(fmt.Sprintf("[Block] RuntimeID %d -> %s", rid, name))
			} else {
				api.Reply(fmt.Sprintf("[Block] RuntimeID %d is unknown (not in local palette dictionary).", rid))
			}
			return
		}

		if rid, ok := api.ResolveBlockRID(query); ok {
			api.Reply(fmt.Sprintf("[Block] %s -> RuntimeID: %d", query, rid))
		} else {
			api.Reply(fmt.Sprintf("[Block] Could not resolve runtime ID for %s.", query))
		}

	case "inspect", "probe":
		InspectCmd(api, args[1:])

	case "count", "stats":
		loaded, count, version := api.PaletteStatus()
		if !loaded {
			api.Reply(fmt.Sprintf("[BlockPalette] Palette data is not loaded (Status: UNLOADED, air RuntimeID: %d). Run 'bebot palette load' first.", api.ActualAirRID()))
			return
		}
		useHashes := api.ServerUseHashes()
		if version != "" {
			api.Reply(fmt.Sprintf("[Block] %d block states registered (Bedrock v%s, serverUseHashes=%v).", count, version, useHashes))
		} else {
			api.Reply(fmt.Sprintf("[Block] %d block states registered (serverUseHashes=%v).", count, useHashes))
		}

	default:
		api.Reply("Usage: block lookup <name|id> | block inspect <x> <y> <z> | block count | block load | block unload | block status")
	}
}
