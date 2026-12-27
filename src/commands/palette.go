package commands

import (
	"fmt"
	"strings"
)

// PaletteCmd handles "bebot palette [load|unload|status]".
func PaletteCmd(api BotAPI, args []string) {
	if len(args) == 0 {
		PaletteStatus(api)
		return
	}

	action := strings.ToLower(args[0])
	switch action {
	case "load", "enable", "on", "start":
		count, version, err := api.LoadPalette()
		if err != nil {
			api.Reply(fmt.Sprintf("[BlockPalette] Failed to load palette: %v", err))
			return
		}
		if version != "" {
			api.Reply(fmt.Sprintf("[BlockPalette] Loaded block palette (%d states active, Bedrock v%s, air RuntimeID: %d).",
				count, version, api.ActualAirRID()))
		} else {
			api.Reply(fmt.Sprintf("[BlockPalette] Loaded block palette (%d states active, air RuntimeID: %d).",
				count, api.ActualAirRID()))
		}

	case "unload", "disable", "off", "clear", "stop":
		api.UnloadPalette()
		api.Reply(fmt.Sprintf("[BlockPalette] Unloaded palette data (air RuntimeID %d preserved). Memory freed.", api.ActualAirRID()))

	case "status", "info":
		PaletteStatus(api)

	default:
		api.Reply("Usage: palette load | unload | status")
	}
}

// PaletteStatus replies with the current block palette status.
func PaletteStatus(api BotAPI) {
	loaded, count, version := api.PaletteStatus()
	if !loaded {
		api.Reply(fmt.Sprintf("[BlockPalette] Status: UNLOADED (air RuntimeID: %d preserved). Run 'bebot palette load' to enable.", api.ActualAirRID()))
		return
	}

	useHashes := api.ServerUseHashes()
	if version != "" {
		api.Reply(fmt.Sprintf("[BlockPalette] Status: LOADED (%d block states active, Bedrock v%s, serverUseHashes=%v, air RuntimeID: %d).",
			count, version, useHashes, api.ActualAirRID()))
	} else {
		api.Reply(fmt.Sprintf("[BlockPalette] Status: LOADED (%d block states active, serverUseHashes=%v, air RuntimeID: %d).",
			count, useHashes, api.ActualAirRID()))
	}
}
