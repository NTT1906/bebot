package bot

import (
	"bebot/src/commands"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// Reply implements commands.BotAPI.
func (b *Bot) Reply(msg string) { b.reply(msg) }

// ServerUseHashes implements commands.BotAPI.
func (b *Bot) ServerUseHashes() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.serverUseHashes
}

// IsAirRuntimeID implements commands.BotAPI.
func (b *Bot) IsAirRuntimeID(rid uint32) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return rid == 0 || (b.mineAirRuntimeIDs != nil && b.mineAirRuntimeIDs[rid])
}

// PaletteStatus implements commands.BotAPI.
func (b *Bot) PaletteStatus() (bool, int, string) {
	if b.blockRegistry == nil || !b.blockRegistry.IsLoaded() {
		return false, 0, ""
	}
	return true, b.blockRegistry.Count(), b.blockRegistry.Version()
}

// ResolveBlockName implements commands.BotAPI.
func (b *Bot) ResolveBlockName(rid uint32) (string, bool) {
	if b.blockRegistry == nil {
		return "", false
	}
	return b.blockRegistry.ResolveName(rid)
}

// ResolveBlockRID implements commands.BotAPI.
func (b *Bot) ResolveBlockRID(name string) (uint32, bool) {
	if b.blockRegistry == nil {
		return 0, false
	}
	return b.blockRegistry.ResolveRID(name)
}

// EnableChunkWindow implements commands.BotAPI.
func (b *Bot) EnableChunkWindow() (int, int, protocol.SubChunkPos) {
	b.mu.Lock()
	pos := b.pos
	b.mu.Unlock()

	subPos := protocol.SubChunkPos{int32(pos.X()) >> 4, int32(pos.Y()) >> 4, int32(pos.Z()) >> 4}
	b.chunkCache.Enable(subPos)
	missing := b.chunkCache.MissingOffsets()
	if len(missing) > 0 {
		b.requestSubChunks(subPos, missing)
	}
	return b.chunkCache.Count(), len(missing), subPos
}

// DisableChunkWindow implements commands.BotAPI.
func (b *Bot) DisableChunkWindow() {
	b.chunkCache.Disable()
}

// ChunkStatus implements commands.BotAPI.
func (b *Bot) ChunkStatus() (bool, int, protocol.SubChunkPos) {
	if !b.chunkCache.IsEnabled() {
		return false, 0, protocol.SubChunkPos{}
	}
	return true, b.chunkCache.Count(), b.chunkCache.Center()
}

// ChunkBlockAt implements commands.BotAPI.
func (b *Bot) ChunkBlockAt(pos protocol.BlockPos) (uint32, bool) {
	return b.chunkCache.BlockAt(pos)
}

// Thin forwarding methods for existing internal callers & tests.
func (b *Bot) TrimMemory() (commands.MemStatsSummary, commands.MemStatsSummary) {
	return commands.TrimMemory()
}
func (b *Bot) execTrimMemory()         { commands.ExecTrimMemory(b) }
func (b *Bot) memCmd(args []string)     { commands.MemCmd(b, args) }
func (b *Bot) paletteCmd(args []string) { commands.PaletteCmd(b, args) }
func (b *Bot) blockCmd(args []string)   { commands.BlockCmd(b, args) }
func (b *Bot) chunkCmd(args []string)   { commands.ChunkCmd(b, args) }
func (b *Bot) inspectCmd(args []string) { commands.InspectCmd(b, args) }
func (b *Bot) helpCmd(p []string) {
	var args []string
	if len(p) > 1 {
		args = p[1:]
	}
	commands.HelpCmd(b, args)
}
