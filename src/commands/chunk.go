package commands

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// ChunkCmd handles "bebot chunk [load|unload|status]".
func ChunkCmd(api BotAPI, args []string) {
	if len(args) == 0 {
		ChunkStatus(api)
		return
	}

	action := strings.ToLower(args[0])
	switch action {
	case "load", "enable", "on", "start":
		count, missing, subPos := api.EnableChunkWindow()
		if missing > 0 {
			api.Reply(fmt.Sprintf("[ChunkCache] Loaded 3x3x3 sub-chunk window (%d/27 cached, requesting %d from server around <%d, %d, %d>).",
				count, missing, subPos.X(), subPos.Y(), subPos.Z()))
		} else {
			api.Reply(fmt.Sprintf("[ChunkCache] Loaded 3x3x3 sub-chunk window (%d/27 active around sub-chunk <%d, %d, %d>).",
				count, subPos.X(), subPos.Y(), subPos.Z()))
		}

	case "unload", "disable", "off", "clear", "stop":
		api.DisableChunkWindow()
		api.Reply("[ChunkCache] Unloaded chunk data. Memory freed.")

	case "status", "info":
		ChunkStatus(api)

	default:
		api.Reply("Usage: chunk load | unload | status")
	}
}

// ChunkStatus replies with the current chunk cache status.
func ChunkStatus(api BotAPI) {
	enabled, count, center := api.ChunkStatus()
	if !enabled {
		api.Reply("[ChunkCache] Status: UNLOADED. Run 'bebot chunk load' to enable.")
		return
	}
	api.Reply(fmt.Sprintf("[ChunkCache] Status: LOADED (%d/27 sub-chunks active, center: <%d, %d, %d>).",
		count, center.X(), center.Y(), center.Z()))
}

// InspectCmd handles "bebot inspect <x> <y> <z>" (or "bebot probe <x> <y> <z>").
func InspectCmd(api BotAPI, args []string) {
	enabled, _, center := api.ChunkStatus()
	if !enabled {
		api.Reply("[ChunkCache] Chunk data is not loaded. Run 'bebot chunk load' first.")
		return
	}

	if len(args) < 3 {
		api.Reply("Usage: inspect <x> <y> <z>")
		return
	}

	x, errX := strconv.ParseInt(args[0], 10, 32)
	y, errY := strconv.ParseInt(args[1], 10, 32)
	z, errZ := strconv.ParseInt(args[2], 10, 32)
	if errX != nil || errY != nil || errZ != nil {
		api.Reply("Invalid coordinates. Usage: inspect <x> <y> <z>")
		return
	}

	target := protocol.BlockPos{int32(x), int32(y), int32(z)}
	rid, found := api.ChunkBlockAt(target)
	if !found {
		api.Reply(fmt.Sprintf("Block at (%d, %d, %d) is outside loaded 3x3x3 window (center: <%d, %d, %d>).",
			target.X(), target.Y(), target.Z(), center.X(), center.Y(), center.Z()))
		return
	}

	isAir := api.IsAirRuntimeID(rid)
	loaded, _, _ := api.PaletteStatus()

	var blockDesc string
	if loaded {
		if name, ok := api.ResolveBlockName(rid); ok {
			blockDesc = fmt.Sprintf("%s (RuntimeID: %d)", name, rid)
		}
	}
	if blockDesc == "" {
		if isAir {
			blockDesc = fmt.Sprintf("minecraft:air (RuntimeID: %d)", rid)
		} else if !loaded {
			blockDesc = fmt.Sprintf("RuntimeID: %d (palette unloaded; run 'bebot palette load')", rid)
		} else {
			blockDesc = fmt.Sprintf("RuntimeID: %d", rid)
		}
	}

	api.Reply(fmt.Sprintf("Block at (%d, %d, %d): %s", target.X(), target.Y(), target.Z(), blockDesc))
}
