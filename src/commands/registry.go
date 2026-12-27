package commands

import (
	"strings"

	"bebot/src/config"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// BotAPI exposes the bot capabilities needed by command handlers in src/commands
// without introducing a circular dependency on package bot.
type BotAPI interface {
	Reply(msg string)
	ActualAirRID() uint32
	ServerUseHashes() bool
	IsAirRuntimeID(rid uint32) bool

	LoadPalette() (count int, version string, err error)
	UnloadPalette()
	PaletteStatus() (loaded bool, count int, version string)
	ResolveBlockName(rid uint32) (string, bool)
	ResolveBlockRID(name string) (uint32, bool)

	EnableChunkWindow() (count int, missing int, center protocol.SubChunkPos)
	DisableChunkWindow()
	ChunkStatus() (enabled bool, count int, center protocol.SubChunkPos)
	ChunkBlockAt(pos protocol.BlockPos) (rid uint32, ok bool)

	ConfigState() (cfg, saved config.Config, path string)
	ApplyConfig(cfg config.Config)
	MarkConfigSaved(cfg config.Config)

	GotoHere(cont bool)
	GotoPlayer(target string, cont bool)
	GotoPos(pos protocol.BlockPos, cont bool)
	StopPathfind() bool

	StartBundleTest(posA, posB protocol.BlockPos, attempts int)
	StopBundleTest()
}

// Handler executes a command given the BotAPI and argument slice (excluding the command name).
type Handler func(api BotAPI, args []string)

// Registry maps lowercase command names and aliases to Handlers.
type Registry struct {
	handlers map[string]Handler
}

// NewRegistry returns an initialized empty command Registry.
func NewRegistry() *Registry {
	return &Registry{handlers: make(map[string]Handler)}
}

// Register binds one or more command names/aliases to handler.
func (r *Registry) Register(handler Handler, names ...string) {
	for _, n := range names {
		r.handlers[strings.ToLower(strings.TrimSpace(n))] = handler
	}
}

// Dispatch runs the registered handler for name, returning true if found.
func (r *Registry) Dispatch(api BotAPI, name string, args []string) bool {
	if r == nil {
		return false
	}
	h, ok := r.handlers[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return false
	}
	h(api, args)
	return true
}

// DefaultRegistry holds all commands migrated to package commands.
var DefaultRegistry = func() *Registry {
	r := NewRegistry()
	r.Register(HelpCmd, "help", "commands", "commandlist", "cmds", "?")
	r.Register(MemCmd, "trim", "gc", "memtrim", "memory", "mem")
	r.Register(PaletteCmd, "palette")
	r.Register(BlockCmd, "block")
	r.Register(ChunkCmd, "chunk")
	r.Register(InspectCmd, "inspect", "probe")
	r.Register(ConfigCmd, "cfg", "config")
	r.Register(GotoCmd, "goto", "pathfind")
	r.Register(StopPathCmd, "stoppath", "cancelpath")
	r.Register(BundleTestCmd, "bundletest")
	r.Register(NetherCmd, "nether")
	return r
}()
