package config

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/pelletier/go-toml"
)

// CurrentConfigVersion defines the latest schema version of config.json / config.toml.
const CurrentConfigVersion = 4

// SkinConfig holds the bot's skin in a dedicated skin.json file.
type SkinConfig struct {
	Type               string `json:"type" toml:"type"`                                                   // "slim", "normal"/"wide", "pack"/"custom"
	Path               string `json:"path" toml:"path"`                                                   // PNG file (slim/normal) or skin pack folder (pack/custom)
	Skin               string `json:"skin" toml:"skin"`                                                   // skin id/index in the pack (pack/custom)
	OverrideAppearance *bool  `json:"override_appearance,omitempty" toml:"override-appearance,omitempty"` // nil defaults to true
}

// DefaultSkinConfig is what "skin default" restores: the standard slim skin.
var DefaultSkinConfig = SkinConfig{Type: "slim", Path: "skin/skin.png"}

// OverrideAppearanceOn returns true unless sc.OverrideAppearance is explicitly set to false.
func OverrideAppearanceOn(sc SkinConfig) bool {
	if sc.OverrideAppearance == nil {
		return true
	}
	return *sc.OverrideAppearance
}

// DefaultDurabilityGuardThreshold is the default remaining durability at or below
// which durability-guard swaps off a tool to prevent it from breaking.
const DefaultDurabilityGuardThreshold = 5

// RulesConfig configures automated bot survival and utility rules.
type RulesConfig struct {
	AutoEat                  *bool `json:"auto_eat,omitempty" toml:"auto-eat,omitempty"`
	AutoRespawn              *bool `json:"auto_respawn,omitempty" toml:"auto-respawn,omitempty"`
	AutoDeathBack            *bool `json:"auto_death_back,omitempty" toml:"auto-death-back,omitempty"`
	AutoTotem                *bool `json:"auto_totem,omitempty" toml:"auto-totem,omitempty"`
	AutoArmor                *bool `json:"auto_armor,omitempty" toml:"auto-armor,omitempty"`
	AutoDoors                *bool `json:"auto_doors,omitempty" toml:"auto-doors,omitempty"`
	AutoScaffold             *bool `json:"auto_scaffold,omitempty" toml:"auto-scaffold,omitempty"`
	AutoTool                 *bool `json:"auto_tool,omitempty" toml:"auto-tool,omitempty"`
	DurabilityGuard          *bool `json:"durability_guard,omitempty" toml:"durability-guard,omitempty"`
	DurabilityGuardThreshold int   `json:"durability_guard_threshold,omitempty" toml:"durability-guard-threshold,omitempty"`
}

// MiningConfig holds parameters for the mining controller.
type MiningConfig struct {
	TimeoutSec float64 `json:"timeout_sec" toml:"timeout_sec"`
}

// MineConfig is an alias for MiningConfig for backward compatibility.
type MineConfig = MiningConfig

// PathfindingWeights controls the relative cost of navigation moves.
// Zero or negative values fall back to the built-in defaults, so partial
// overrides are safe. Keep these defaults in sync with pathfind.DefaultWeights.
type PathfindingWeights struct {
	WalkCardinal float64 `json:"walk_cardinal,omitempty" toml:"walk-cardinal,omitempty"`
	WalkDiagonal float64 `json:"walk_diagonal,omitempty" toml:"walk-diagonal,omitempty"`
	StepUp       float64 `json:"step_up,omitempty" toml:"step-up,omitempty"`
	Drop1        float64 `json:"drop_1,omitempty" toml:"drop-1,omitempty"`
	Drop2        float64 `json:"drop_2,omitempty" toml:"drop-2,omitempty"`
	Drop3        float64 `json:"drop_3,omitempty" toml:"drop-3,omitempty"`
	WaterPenalty float64 `json:"water_penalty,omitempty" toml:"water-penalty,omitempty"`
	ClimbUp      float64 `json:"climb_up,omitempty" toml:"climb-up,omitempty"`
	ClimbDown    float64 `json:"climb_down,omitempty" toml:"climb-down,omitempty"`
	GapJump      float64 `json:"gap_jump,omitempty" toml:"gap-jump,omitempty"`
	Vertical     float64 `json:"vertical,omitempty" toml:"vertical,omitempty"`
}

// DefaultEquipItemMode is the default equip protocol mode ("item_stack" or "legacy").
const DefaultEquipItemMode = "item_stack"

// EquipItemMode returns the configured equip item mode ("item_stack" or "legacy"),
// defaulting to DefaultEquipItemMode when unset or unrecognized.
func EquipItemMode(cfg Config) string {
	switch strings.ToLower(strings.TrimSpace(cfg.Behaviour.EquipItemMode)) {
	case "legacy":
		return "legacy"
	case "item_stack", "itemstack", "stack", "":
		return DefaultEquipItemMode
	default:
		return DefaultEquipItemMode
	}
}

// DefaultPathfindingWeights returns the built-in move costs.
func DefaultPathfindingWeights() PathfindingWeights {
	return PathfindingWeights{
		WalkCardinal: 1.00,
		WalkDiagonal: 1.41421356237309504880,
		StepUp:       1.60,
		Drop1:        1.10,
		Drop2:        1.60,
		Drop3:        2.20,
		WaterPenalty: 0.20,
		ClimbUp:      1.20,
		ClimbDown:    1.00,
		GapJump:      12.0,
		Vertical:     1.20,
	}
}

// Sanitized returns a copy with unset/invalid weights replaced by their defaults.
func (w PathfindingWeights) Sanitized() PathfindingWeights {
	d := DefaultPathfindingWeights()
	if w.WalkCardinal <= 0 {
		w.WalkCardinal = d.WalkCardinal
	}
	if w.WalkDiagonal <= 0 {
		w.WalkDiagonal = d.WalkDiagonal
	}
	if w.StepUp <= 0 {
		w.StepUp = d.StepUp
	}
	if w.Drop1 <= 0 {
		w.Drop1 = d.Drop1
	}
	if w.Drop2 <= 0 {
		w.Drop2 = d.Drop2
	}
	if w.Drop3 <= 0 {
		w.Drop3 = d.Drop3
	}
	if w.WaterPenalty <= 0 {
		w.WaterPenalty = d.WaterPenalty
	}
	if w.ClimbUp <= 0 {
		w.ClimbUp = d.ClimbUp
	}
	if w.ClimbDown <= 0 {
		w.ClimbDown = d.ClimbDown
	}
	if w.GapJump <= 0 {
		w.GapJump = d.GapJump
	}
	if w.Vertical <= 0 {
		w.Vertical = d.Vertical
	}
	return w
}

// DefaultPathfindingContinueRetryMs is the base retry interval (ms) for `goto ... true` when waiting/stuck.
const DefaultPathfindingContinueRetryMs = 1000

// PathfindingConfig configures 3D path planning and its data auto-loading.
// AutoLoad is nil by default (true): goto loads missing palette and chunk data
// automatically unless explicitly disabled.
type PathfindingConfig struct {
	AutoLoad        *bool              `json:"auto_load,omitempty" toml:"auto-load,omitempty"`
	MaxNodes        int                `json:"max_nodes,omitempty" toml:"max-nodes,omitempty"`
	TimeoutMs       int                `json:"timeout_ms,omitempty" toml:"timeout-ms,omitempty"`
	ContinueRetryMs int                `json:"continue_retry_ms,omitempty" toml:"continue-retry-ms,omitempty"`
	AllowDiagonals  *bool              `json:"allow_diagonals,omitempty" toml:"allow-diagonals,omitempty"`
	AllowDrops     *bool              `json:"allow_drops,omitempty" toml:"allow-drops,omitempty"`
	AllowGapJumps  *bool              `json:"allow_gap_jumps,omitempty" toml:"allow-gap-jumps,omitempty"`
	SilentLogs     *bool              `json:"silent_logs,omitempty" toml:"silent-logs,omitempty"`
	Weights        PathfindingWeights `json:"weights,omitzero" toml:"weights,omitzero"`
}

// DefaultRenderDistance is the fallback chunk radius if unspecified or <= 0.
const DefaultRenderDistance = 4

// DefaultServerStallThresholdMs is the fallback duration without server packets before considering the server stalled.
const DefaultServerStallThresholdMs = 250

// DefaultNearestPlayerScanTicks is the fallback interval (in 20 Hz game ticks) between nearest-player scans.
const DefaultNearestPlayerScanTicks = 5

// DefaultDropItemMode is the default drop protocol mode ("item_stack" or "legacy").
const DefaultDropItemMode = "item_stack"

// DropItemMode returns the configured drop item mode ("item_stack" or "legacy"),
// defaulting to DefaultDropItemMode when unset or unrecognized.
func DropItemMode(cfg Config) string {
	switch strings.ToLower(strings.TrimSpace(cfg.Behaviour.DropItemMode)) {
	case "legacy":
		return "legacy"
	case "item_stack", "itemstack", "stack", "":
		return DefaultDropItemMode
	default:
		return DefaultDropItemMode
	}
}

// NoteFloorConfig holds parameters for the NoteFloor player/builder.
type NoteFloorConfig struct {
	Mode     string `json:"mode,omitempty" toml:"mode,omitempty"`
	Layout   string `json:"layout,omitempty" toml:"layout,omitempty"`
	SyncTick *bool  `json:"sync_tick,omitempty" toml:"sync-tick,omitempty"`
	Expand   *bool  `json:"expand,omitempty" toml:"expand,omitempty"`
}

// DefaultNoteFloorMode is the default notefloor mode ("mono" or "multiple").
const DefaultNoteFloorMode = "mono"

// DefaultNoteFloorLayout is the default notefloor floor layout ("v1" or "v2").
const DefaultNoteFloorLayout = "v1"

// NoteFloorMode returns the configured notefloor mode ("mono" or "multiple"),
// defaulting to DefaultNoteFloorMode when unset or unrecognized.
func NoteFloorMode(cfg Config) string {
	switch strings.ToLower(strings.TrimSpace(cfg.Behaviour.NoteFloor.Mode)) {
	case "multiple", "multi":
		return "multiple"
	case "mono", "":
		return DefaultNoteFloorMode
	default:
		return DefaultNoteFloorMode
	}
}

// NoteFloorLayout returns the configured notefloor layout ("v1" or "v2"),
// defaulting to DefaultNoteFloorLayout when unset or unrecognized.
func NoteFloorLayout(cfg Config) string {
	switch strings.ToLower(strings.TrimSpace(cfg.Behaviour.NoteFloor.Layout)) {
	case "v2", "walk", "walkable":
		return "v2"
	case "v1", "boxed", "default", "":
		return DefaultNoteFloorLayout
	default:
		return DefaultNoteFloorLayout
	}
}

// NoteFloorSyncTickOn returns true when NoteFloor playback is synced directly to
// the 20 TPS moveTick loop instead of using an independent time.Timer.
func NoteFloorSyncTickOn(cfg Config) bool {
	if cfg.Behaviour.NoteFloor.SyncTick == nil {
		return false
	}
	return *cfg.Behaviour.NoteFloor.SyncTick
}

// NoteFloorExpandOn returns true when NoteFloor build prefers placing new
// under-blocks and note blocks in empty air spots across all reachable layers
// (while note blocks remain in inventory) instead of replacing surplus instruments.
func NoteFloorExpandOn(cfg Config) bool {
	if cfg.Behaviour.NoteFloor.Expand == nil {
		return false
	}
	return *cfg.Behaviour.NoteFloor.Expand
}

// DebugPacketDumpConfig configures packet-level debug dumping.
type DebugPacketDumpConfig struct {
	Text            *bool `json:"text,omitempty" toml:"text,omitempty"`
	SubChunkRequest *bool `json:"sub_chunk_request,omitempty" toml:"sub-chunk-request,omitempty"`
	PlayerLocation  *bool `json:"player_location,omitempty" toml:"player-location,omitempty"`
	LocatorBar      *bool `json:"locator_bar,omitempty" toml:"locator-bar,omitempty"`
	BlockEvent      *bool `json:"block_event,omitempty" toml:"block-event,omitempty"`
	Inventory       *bool `json:"inventory,omitempty" toml:"inventory,omitempty"`
}

// DebugDumpConfig groups debug dump toggles.
type DebugDumpConfig struct {
	Packet DebugPacketDumpConfig `json:"packet,omitzero" toml:"packet,omitzero"`
}

// DebugConfig configures debug logging and packet dumps.
type DebugConfig struct {
	Dump DebugDumpConfig `json:"dump,omitzero" toml:"dump,omitzero"`
}

// Config represents the top-level configuration loaded from config.json or config.toml.
type Config struct {
	Version          int    `json:"version" toml:"version"`
	Superuser        string `json:"superuser" toml:"superuser"`
	CommandsViaChat  *bool  `json:"commands_via_chat,omitempty" toml:"commands-via-chat,omitempty"`
	FreeMemAfterJoin *bool  `json:"free_mem_after_join,omitempty" toml:"free-mem-after-join,omitempty"`
	LogToFile        *bool  `json:"log_to_file,omitempty" toml:"log-to-file,omitempty"`
	Server           struct {
		Host string `json:"host" toml:"host"`
		Port int    `json:"port" toml:"port"`
	} `json:"server" toml:"server"`
	SkinFile         string     `json:"skin_file,omitempty" toml:"skin-file,omitempty"`
	Skin             SkinConfig `json:"skin,omitempty" toml:"skin,omitempty"`
	BlockPalettePath string     `json:"block_palette_path,omitempty" toml:"block-palette-path,omitempty"`
	Behaviour        struct {
		WalkSpeed              float32           `json:"walk_speed" toml:"walk-speed"`
		RenderDistance         int32             `json:"render_distance" toml:"render-distance"`
		ReconnectBaseDelayMs   int               `json:"reconnect_base_delay_ms" toml:"reconnect-base-delay-ms"`
		ServerStallThresholdMs int               `json:"server_stall_threshold_ms" toml:"server-stall-threshold-ms"`
		NearestPlayerScanTicks int               `json:"nearest_player_scan_ticks" toml:"nearest-player-scan-ticks"`
		DedupBotReply          *bool             `json:"dedup_bot_reply,omitempty" toml:"dedup-bot-reply,omitempty"`
		PaletteLoad            *bool             `json:"palette_load,omitempty" toml:"palette-load,omitempty"`
		ChunkLoad              *bool             `json:"chunk_load,omitempty" toml:"chunk-load,omitempty"`
		DropItemMode           string            `json:"drop_item_mode,omitempty" toml:"drop-item-mode,omitempty"`
		EquipItemMode          string            `json:"equip_item_mode,omitempty" toml:"equip-item-mode,omitempty"`
		NoteFloor              NoteFloorConfig   `json:"notefloor,omitzero" toml:"notefloor,omitzero"`
		NoteFloorMode          string            `json:"notefloor_mode,omitempty" toml:"notefloor-mode,omitempty"`
		NoteFloorSyncTick      *bool             `json:"notefloor_sync_tick,omitempty" toml:"notefloor-sync-tick,omitempty"`
		NoteFloorExpand        *bool             `json:"notefloor_expand,omitempty" toml:"notefloor-expand,omitempty"`
		Pathfinding            PathfindingConfig `json:"pathfinding" toml:"pathfinding"`
		Mining                 MiningConfig      `json:"mining" toml:"mining"`
		Rules                  RulesConfig       `json:"rules,omitzero" toml:"rules,omitzero"`
	} `json:"behaviour" toml:"behaviour"`
	Debug DebugConfig `json:"debug,omitzero" toml:"debug,omitzero"`
}

// FreeMemAfterJoinOn returns true unless explicitly set to false (defaults to true).
func FreeMemAfterJoinOn(cfg Config) bool {
	if cfg.FreeMemAfterJoin == nil {
		return true
	}
	return *cfg.FreeMemAfterJoin
}

// LogToFileOn returns true unless explicitly set to false (defaults to true).
func LogToFileOn(cfg Config) bool {
	if cfg.LogToFile == nil {
		return true
	}
	return *cfg.LogToFile
}

// PaletteLoadOn reports whether the block palette should be loaded on join.
// Defaults to true to preserve existing behavior.
func PaletteLoadOn(cfg Config) bool {
	if cfg.Behaviour.PaletteLoad == nil {
		return true
	}
	return *cfg.Behaviour.PaletteLoad
}

// DedupBotReplyOn reports whether incoming chat echoes of the bot's own replies
// should be suppressed from console chat output. Defaults to true.
func DedupBotReplyOn(cfg Config) bool {
	if cfg.Behaviour.DedupBotReply == nil {
		return true
	}
	return *cfg.Behaviour.DedupBotReply
}

// DebugDumpPacketTextOn reports whether Text/Chat packet dumps should be logged
// in debug mode. Defaults to false.
func DebugDumpPacketTextOn(cfg Config) bool {
	if cfg.Debug.Dump.Packet.Text == nil {
		return false
	}
	return *cfg.Debug.Dump.Packet.Text
}

// DebugDumpPacketInventoryOn reports whether InventoryContent/InventorySlot trace
// dumps should be emitted in debug mode. Defaults to false.
func DebugDumpPacketInventoryOn(cfg Config) bool {
	if cfg.Debug.Dump.Packet.Inventory == nil {
		return false
	}
	return *cfg.Debug.Dump.Packet.Inventory
}

// DebugDumpPacketSubChunkRequestOn reports whether outgoing SubChunkRequest logs
// should be emitted in debug mode. Defaults to false.
func DebugDumpPacketSubChunkRequestOn(cfg Config) bool {
	if cfg.Debug.Dump.Packet.SubChunkRequest == nil {
		return false
	}
	return *cfg.Debug.Dump.Packet.SubChunkRequest
}

// DebugDumpPacketPlayerLocationOn reports whether PlayerLocation update logs
// should be emitted in debug mode. Defaults to false.
func DebugDumpPacketPlayerLocationOn(cfg Config) bool {
	if cfg.Debug.Dump.Packet.PlayerLocation == nil {
		return false
	}
	return *cfg.Debug.Dump.Packet.PlayerLocation
}

// DebugDumpPacketLocatorBarOn reports whether LocatorBar update logs
// should be emitted in debug mode. Defaults to false.
func DebugDumpPacketLocatorBarOn(cfg Config) bool {
	if cfg.Debug.Dump.Packet.LocatorBar == nil {
		return false
	}
	return *cfg.Debug.Dump.Packet.LocatorBar
}

// DebugDumpPacketBlockEventOn reports whether BlockEvent logs
// should be emitted in debug mode. Defaults to false.
func DebugDumpPacketBlockEventOn(cfg Config) bool {
	if cfg.Debug.Dump.Packet.BlockEvent == nil {
		return false
	}
	return *cfg.Debug.Dump.Packet.BlockEvent
}

// ChunkLoadOn reports whether the chunk cache should be enabled on join.
// Defaults to false: terrain is loaded on demand via `chunk load`.
func ChunkLoadOn(cfg Config) bool {
	if cfg.Behaviour.ChunkLoad == nil {
		return false
	}
	return *cfg.Behaviour.ChunkLoad
}

// PathfindingAutoLoadOn reports whether goto may enable missing palette/chunk
// data automatically. Defaults to true.
func PathfindingAutoLoadOn(cfg Config) bool {
	auto := cfg.Behaviour.Pathfinding.AutoLoad
	if auto == nil {
		return true
	}
	return *auto
}

// PathfindingAllowDiagonalsOn reports whether diagonal moves are allowed.
// Defaults to the pathfinding package default (false).
func PathfindingAllowDiagonalsOn(cfg Config) bool {
	v := cfg.Behaviour.Pathfinding.AllowDiagonals
	if v == nil {
		return false
	}
	return *v
}

// PathfindingAllowDropsOn reports whether ledge drops are allowed.
// Defaults to the pathfinding package default (true).
func PathfindingAllowDropsOn(cfg Config) bool {
	v := cfg.Behaviour.Pathfinding.AllowDrops
	if v == nil {
		return true
	}
	return *v
}

// PathfindingAllowGapJumpsOn reports whether 1-2 block gap jumps are allowed.
// Defaults to true.
func PathfindingAllowGapJumpsOn(cfg Config) bool {
	v := cfg.Behaviour.Pathfinding.AllowGapJumps
	if v == nil {
		return true
	}
	return *v
}

// PathfindingSilentLogsOn reports whether pathfinding node/path console logs
// should be suppressed. Defaults to false.
func PathfindingSilentLogsOn(cfg Config) bool {
	v := cfg.Behaviour.Pathfinding.SilentLogs
	if v == nil {
		return false
	}
	return *v
}

// PathfindingContinueRetryTicks returns the base retry interval in 20 Hz ticks
// for `goto ... true` when stuck or waiting (defaults to 20 ticks / 1000ms).
func (cfg Config) PathfindingContinueRetryTicks() uint64 {
	ms := cfg.Behaviour.Pathfinding.ContinueRetryMs
	if ms <= 0 {
		ms = DefaultPathfindingContinueRetryMs
	}
	ticks := uint64(ms / 50)
	if ticks < 1 {
		return 1
	}
	return ticks
}

// RuleAutoEatOn reports whether auto-eat is enabled. Defaults to false.
func RuleAutoEatOn(cfg Config) bool {
	return cfg.Behaviour.Rules.AutoEat != nil && *cfg.Behaviour.Rules.AutoEat
}

// RuleAutoRespawnOn reports whether auto-respawn is enabled. Defaults to false.
func RuleAutoRespawnOn(cfg Config) bool {
	return cfg.Behaviour.Rules.AutoRespawn != nil && *cfg.Behaviour.Rules.AutoRespawn
}

// RuleAutoDeathBackOn reports whether returning to the death waypoint after
// auto-respawn is enabled. Defaults to false.
func RuleAutoDeathBackOn(cfg Config) bool {
	return cfg.Behaviour.Rules.AutoDeathBack != nil && *cfg.Behaviour.Rules.AutoDeathBack
}

// RuleAutoTotemOn reports whether auto-totem offhand equipping is enabled. Defaults to false.
func RuleAutoTotemOn(cfg Config) bool {
	return cfg.Behaviour.Rules.AutoTotem != nil && *cfg.Behaviour.Rules.AutoTotem
}

// RuleAutoArmorOn reports whether auto-armor equipping is enabled. Defaults to false.
func RuleAutoArmorOn(cfg Config) bool {
	return cfg.Behaviour.Rules.AutoArmor != nil && *cfg.Behaviour.Rules.AutoArmor
}

// RuleAutoDoorsOn reports whether opening wooden doors/fence gates during
// pathfinding is enabled. Defaults to false.
func RuleAutoDoorsOn(cfg Config) bool {
	return cfg.Behaviour.Rules.AutoDoors != nil && *cfg.Behaviour.Rules.AutoDoors
}

// RuleAutoScaffoldOn reports whether bridging/pillaring with hotbar blocks
// during pathfinding is enabled. Defaults to false.
func RuleAutoScaffoldOn(cfg Config) bool {
	return cfg.Behaviour.Rules.AutoScaffold != nil && *cfg.Behaviour.Rules.AutoScaffold
}

// RuleAutoToolOn reports whether auto-tool selection during mining/breaking is
// enabled. Defaults to false.
func RuleAutoToolOn(cfg Config) bool {
	return cfg.Behaviour.Rules.AutoTool != nil && *cfg.Behaviour.Rules.AutoTool
}

// RuleDurabilityGuardOn reports whether swapping off tools at or below
// DurabilityGuardThreshold remaining durability is enabled. Defaults to false.
func RuleDurabilityGuardOn(cfg Config) bool {
	return cfg.Behaviour.Rules.DurabilityGuard != nil && *cfg.Behaviour.Rules.DurabilityGuard
}

// DurabilityGuardThreshold returns the remaining durability threshold at or
// below which durability-guard swaps off a tool (defaults to 5).
func (cfg Config) DurabilityGuardThreshold() int {
	if cfg.Behaviour.Rules.DurabilityGuardThreshold <= 0 {
		return DefaultDurabilityGuardThreshold
	}
	return cfg.Behaviour.Rules.DurabilityGuardThreshold
}

// ServerStallThreshold returns the configured duration without server packets before considering the server stalled.
func (cfg Config) ServerStallThreshold() time.Duration {
	ms := cfg.Behaviour.ServerStallThresholdMs
	if ms <= 0 {
		ms = DefaultServerStallThresholdMs
	}
	return time.Duration(ms) * time.Millisecond
}

// NearestPlayerScanTicks returns the configured interval in 20 Hz game ticks between nearest-player scans.
func (cfg Config) NearestPlayerScanTicks() int {
	ticks := cfg.Behaviour.NearestPlayerScanTicks
	if ticks <= 0 {
		return DefaultNearestPlayerScanTicks
	}
	return ticks
}

// RenderDistance returns the configured chunk radius, falling back to DefaultRenderDistance if <= 0.
func (cfg Config) RenderDistance() int32 {
	if cfg.Behaviour.RenderDistance <= 0 {
		return DefaultRenderDistance
	}
	return cfg.Behaviour.RenderDistance
}

// BaseReconnectDelay returns the configured base reconnect backoff.
func BaseReconnectDelay(cfg Config) time.Duration {
	d := time.Duration(cfg.Behaviour.ReconnectBaseDelayMs) * time.Millisecond
	if d <= 0 {
		d = 5 * time.Second
	}
	return d
}

// migrateConfig migrates a config from an older schema version to the target version.
func migrateConfig(cfg Config, fromVer, toVer int) Config {
	for v := fromVer; v < toVer; v++ {
		switch v {
		case 0:
			// Migration from v0 (unversioned legacy) to v1
			cfg.Version = 1
			if cfg.Behaviour.RenderDistance <= 0 {
				cfg.Behaviour.RenderDistance = DefaultRenderDistance
			}
			if cfg.Behaviour.ServerStallThresholdMs <= 0 {
				cfg.Behaviour.ServerStallThresholdMs = DefaultServerStallThresholdMs
			}
			if cfg.Behaviour.WalkSpeed <= 0 {
				cfg.Behaviour.WalkSpeed = 0.15
			}
			if cfg.Behaviour.ReconnectBaseDelayMs <= 0 {
				cfg.Behaviour.ReconnectBaseDelayMs = 5000
			}
			if cfg.Behaviour.Mining.TimeoutSec <= 0 {
				cfg.Behaviour.Mining.TimeoutSec = 3.0
			}
		case 1:
			// Migration from v1 to v2: remove legacy target coordinates, unify skin_file
			cfg.Version = 2
			if cfg.SkinFile == "" && cfg.Skin.Path != "" {
				cfg.SkinFile = "data/skin.json"
			}
			cfg.Skin = SkinConfig{} // clear legacy embedded skin once unified
		case 2:
			// Migration from v2 to v3: top-level mining moved into behaviour.mining
			cfg.Version = 3
		case 3:
			// Migration from v3 to v4: flat behaviour.notefloor_* fields moved into behaviour.notefloor
			cfg.Version = 4
			if cfg.Behaviour.NoteFloor.Mode == "" && cfg.Behaviour.NoteFloorMode != "" {
				cfg.Behaviour.NoteFloor.Mode = cfg.Behaviour.NoteFloorMode
			}
			if cfg.Behaviour.NoteFloor.SyncTick == nil && cfg.Behaviour.NoteFloorSyncTick != nil {
				cfg.Behaviour.NoteFloor.SyncTick = cfg.Behaviour.NoteFloorSyncTick
			}
			if cfg.Behaviour.NoteFloor.Expand == nil && cfg.Behaviour.NoteFloorExpand != nil {
				cfg.Behaviour.NoteFloor.Expand = cfg.Behaviour.NoteFloorExpand
			}
			cfg.Behaviour.NoteFloorMode = ""
			cfg.Behaviour.NoteFloorSyncTick = nil
			cfg.Behaviour.NoteFloorExpand = nil
		}
	}
	return cfg
}

type legacyBehaviour struct {
	WalkSpeed              float32 `json:"walkSpeed" toml:"walkSpeed"`
	RenderDistance         int32   `json:"renderDistance" toml:"renderDistance"`
	ReconnectBaseDelayMs   int     `json:"reconnectBaseDelayMs" toml:"reconnectBaseDelayMs"`
	ServerStallThresholdMs int     `json:"serverStallThresholdMs" toml:"serverStallThresholdMs"`
}

type legacyConfig struct {
	Behaviour legacyBehaviour `json:"behaviour"`
	Mine      MiningConfig    `json:"mine" toml:"mine"`
	Mining    MiningConfig    `json:"mining" toml:"mining"`
}

// IsDefaultKeyword reports whether s is one of the magic default keywords ("default", "def", "~").
func IsDefaultKeyword(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "default", "def", "~":
		return true
	default:
		return false
	}
}

func stripDefaultKeywords(m map[string]any, t reflect.Type) map[string]any {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return m
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		var fieldType reflect.Type
		for i := 0; i < t.NumField(); i++ {
			sf := t.Field(i)
			jn := strings.Split(sf.Tag.Get("json"), ",")[0]
			tn := strings.Split(sf.Tag.Get("toml"), ",")[0]
			if strings.EqualFold(k, jn) || (tn != "" && strings.EqualFold(k, tn)) || strings.EqualFold(k, sf.Name) {
				fieldType = sf.Type
				break
			}
		}
		if fieldType != nil {
			ft := fieldType
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if str, ok := v.(string); ok && ft.Kind() != reflect.String && IsDefaultKeyword(str) {
				continue
			}
			if sub, ok := v.(map[string]any); ok && ft.Kind() == reflect.Struct {
				v = stripDefaultKeywords(sub, ft)
			}
		}
		out[k] = v
	}
	return out
}

// LoadConfig reads config from a JSON or TOML file, validating schema and performing version migrations if needed.
func LoadConfig(path string) (Config, error) {
	var cfg Config
	b, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	isTOML := strings.HasSuffix(strings.ToLower(path), ".toml")
	if isTOML {
		var rawMap map[string]any
		if tree, err := toml.LoadBytes(b); err == nil {
			rawMap = stripDefaultKeywords(tree.ToMap(), reflect.TypeOf(cfg))
			if cleanBytes, merr := toml.Marshal(rawMap); merr == nil {
				b = cleanBytes
			}
		}
		if err := toml.Unmarshal(b, &cfg); err != nil {
			return cfg, err
		}
	} else {
		var rawMap map[string]any
		if err := json.Unmarshal(b, &rawMap); err == nil && rawMap != nil {
			rawMap = stripDefaultKeywords(rawMap, reflect.TypeOf(cfg))
			if cleanBytes, merr := json.Marshal(rawMap); merr == nil {
				b = cleanBytes
			}
		}
		if err := json.Unmarshal(b, &cfg); err != nil {
			return cfg, err
		}
	}

	migrated := false

	// Legacy camelCase migration: if older keys are present, copy to snake_case fields.
	var leg legacyConfig
	if isTOML {
		_ = toml.Unmarshal(b, &leg)
	} else {
		_ = json.Unmarshal(b, &leg)
	}

	if leg.Behaviour.WalkSpeed != 0 && cfg.Behaviour.WalkSpeed == 0 {
		cfg.Behaviour.WalkSpeed = leg.Behaviour.WalkSpeed
		migrated = true
	}
	if leg.Behaviour.RenderDistance != 0 && cfg.Behaviour.RenderDistance == 0 {
		cfg.Behaviour.RenderDistance = leg.Behaviour.RenderDistance
		migrated = true
	}
	if leg.Behaviour.ReconnectBaseDelayMs != 0 && cfg.Behaviour.ReconnectBaseDelayMs == 0 {
		cfg.Behaviour.ReconnectBaseDelayMs = leg.Behaviour.ReconnectBaseDelayMs
		migrated = true
	}
	if leg.Behaviour.ServerStallThresholdMs != 0 && cfg.Behaviour.ServerStallThresholdMs == 0 {
		cfg.Behaviour.ServerStallThresholdMs = leg.Behaviour.ServerStallThresholdMs
		migrated = true
	}
	if leg.Mine.TimeoutSec != 0 && cfg.Behaviour.Mining.TimeoutSec == 0 {
		cfg.Behaviour.Mining.TimeoutSec = leg.Mine.TimeoutSec
		migrated = true
	}
	if leg.Mining.TimeoutSec != 0 && cfg.Behaviour.Mining.TimeoutSec == 0 {
		cfg.Behaviour.Mining.TimeoutSec = leg.Mining.TimeoutSec
		migrated = true
	}

	// Detect presence of legacy keys in JSON to trigger migration even when default values match
	if !isTOML {
		legacyKeys := []string{`"walkSpeed"`, `"renderDistance"`, `"reconnectBaseDelayMs"`, `"serverStallThresholdMs"`, `"target"`, `"mine":`, `"mine" :`}
		for _, k := range legacyKeys {
			if strings.Contains(string(b), k) {
				migrated = true
				break
			}
		}
	}

	if cfg.Version < CurrentConfigVersion {
		migrated = true
		cfg = migrateConfig(cfg, cfg.Version, CurrentConfigVersion)
	} else if cfg.Version > CurrentConfigVersion {
		log.Printf("bebot: warning: config version %d is newer than supported version %d\n", cfg.Version, CurrentConfigVersion)
	}

	if cfg.Server.Host == "" {
		return cfg, fmt.Errorf("server.host is required")
	}
	if cfg.Behaviour.RenderDistance <= 0 {
		cfg.Behaviour.RenderDistance = DefaultRenderDistance
	}
	if cfg.Behaviour.ServerStallThresholdMs <= 0 {
		cfg.Behaviour.ServerStallThresholdMs = DefaultServerStallThresholdMs
	}
	if cfg.Behaviour.NearestPlayerScanTicks <= 0 {
		cfg.Behaviour.NearestPlayerScanTicks = DefaultNearestPlayerScanTicks
	}
	if cfg.Behaviour.WalkSpeed <= 0 {
		cfg.Behaviour.WalkSpeed = 0.15
	}
	if cfg.Behaviour.ReconnectBaseDelayMs <= 0 {
		cfg.Behaviour.ReconnectBaseDelayMs = 5000
	}
	if cfg.Behaviour.Mining.TimeoutSec <= 0 {
		cfg.Behaviour.Mining.TimeoutSec = 3.0
	}

	if migrated {
		if err := SaveConfig(path, cfg); err == nil {
			log.Printf("bebot: upgraded %s to config version %d\n", path, cfg.Version)
		}
	}

	return cfg, nil
}

// SaveConfig writes config to a JSON or TOML file depending on the file extension.
func SaveConfig(path string, cfg Config) error {
	if cfg.Version <= 0 {
		cfg.Version = CurrentConfigVersion
	}
	if strings.HasSuffix(strings.ToLower(path), ".toml") {
		data, err := toml.Marshal(cfg)
		if err != nil {
			return err
		}
		return os.WriteFile(path, data, 0644)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

type legacySkinConfig struct {
	OverrideAppearance *bool `json:"overrideAppearance"`
}

// LoadSkin reads the bot's skin config from its dedicated skin.json file.
func LoadSkin(path string) (SkinConfig, error) {
	var sc SkinConfig
	targetPath := path
	b, err := os.ReadFile(targetPath)
	if err != nil && (targetPath == "data/skin.json" || targetPath == filepath.Clean("data/skin.json")) {
		if fallbackB, fallbackErr := os.ReadFile("skin.json"); fallbackErr == nil {
			b = fallbackB
			err = nil
		}
	}
	if err != nil {
		return sc, err
	}
	if err := json.Unmarshal(b, &sc); err != nil {
		return sc, err
	}
	// Migrate legacy camelCase overrideAppearance if needed
	if sc.OverrideAppearance == nil {
		var leg legacySkinConfig
		if json.Unmarshal(b, &leg) == nil && leg.OverrideAppearance != nil {
			sc.OverrideAppearance = leg.OverrideAppearance
		}
	}
	if sc.Type == "" {
		sc.Type = DefaultSkinConfig.Type
	}
	if sc.Path == "" {
		sc.Path = DefaultSkinConfig.Path
	}
	return sc, nil
}

// SaveSkin writes the skin config to its dedicated skin.json file.
func SaveSkin(path string, sc SkinConfig) error {
	data, err := json.MarshalIndent(sc, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0755)
	}
	return os.WriteFile(path, data, 0644)
}

// ResolveSkinConfig resolves a skin configuration from an input path, which can be:
//  1. Direct .png file path (e.g. "skin/skin.png" or "my_skin.png"):
//     Uses the PNG image directly as a classic skin, and directs future in-game skin saves
//     to defaultSavePath (e.g. "data/skin.json").
//  2. A .json skin configuration file:
//     Loads the JSON configuration and saves future in-game updates back to that JSON file.
//  3. Empty string:
//     Falls back to defaultSavePath, then legacy embedded config if provided, then DefaultSkinConfig.
func ResolveSkinConfig(rawTarget string, defaultSavePath string, legacyCfg SkinConfig) (SkinConfig, string, error) {
	if defaultSavePath == "" {
		defaultSavePath = "data/skin.json"
	}

	target := strings.TrimSpace(rawTarget)

	// Case 1: Direct .png image file
	if strings.EqualFold(filepath.Ext(target), ".png") {
		resolvedPNG := target
		if _, err := os.Stat(resolvedPNG); err != nil {
			// Try looking in common skin directories
			candidates := []string{
				filepath.Join("skin", target),
				filepath.Join("data", "skins", target),
				filepath.Join("data", target),
			}
			found := false
			for _, cand := range candidates {
				if _, errStat := os.Stat(cand); errStat == nil {
					resolvedPNG = cand
					found = true
					break
				}
			}
			if !found {
				return DefaultSkinConfig, defaultSavePath, fmt.Errorf("direct skin png %q not found", target)
			}
		}

		sc := SkinConfig{
			Type: "slim",
			Path: resolvedPNG,
		}
		// When skin is changed in-game, save to default JSON file
		return sc, defaultSavePath, nil
	}

	// Case 2: Explicit JSON file path
	if target != "" && target != defaultSavePath {
		sc, err := LoadSkin(target)
		if err == nil {
			return sc, target, nil
		}
		return DefaultSkinConfig, defaultSavePath, fmt.Errorf("failed to load skin config from %q: %w", target, err)
	}

	// Case 3: Default save path or fallback
	sc, err := LoadSkin(defaultSavePath)
	if err == nil {
		return sc, defaultSavePath, nil
	}

	// Check if legacy config had an embedded skin
	if legacyCfg.Path != "" {
		if legacyCfg.Type == "" {
			legacyCfg.Type = DefaultSkinConfig.Type
		}
		return legacyCfg, defaultSavePath, nil
	}

	return DefaultSkinConfig, defaultSavePath, nil
}
