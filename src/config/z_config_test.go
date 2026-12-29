package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadConfig_UnversionedMigration(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	// Legacy v0 config without "version" field
	rawLegacy := `{
  "superuser": "Tester",
  "server": {
    "host": "127.0.0.1",
    "port": 19132
  },
  "behaviour": {
    "walkSpeed": 0.2
  }
}`
	if err := os.WriteFile(configPath, []byte(rawLegacy), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	cfg, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if cfg.Version != CurrentConfigVersion {
		t.Errorf("expected version %d, got %d", CurrentConfigVersion, cfg.Version)
	}
	if cfg.Superuser != "Tester" {
		t.Errorf("expected superuser Tester, got %s", cfg.Superuser)
	}
	if cfg.Behaviour.WalkSpeed != 0.2 {
		t.Errorf("expected walkSpeed 0.2, got %f", cfg.Behaviour.WalkSpeed)
	}
	if cfg.Behaviour.RenderDistance != DefaultRenderDistance {
		t.Errorf("expected default renderDistance %d, got %d", DefaultRenderDistance, cfg.Behaviour.RenderDistance)
	}

	// Verify the file was upgraded on disk with snake_case layout
	diskData, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read upgraded config: %v", err)
	}
	if strings.Contains(string(diskData), `"walkSpeed"`) {
		t.Errorf("expected legacy walkSpeed to be removed from disk, got: %s", string(diskData))
	}
	if !strings.Contains(string(diskData), `"walk_speed": 0.2`) {
		t.Errorf("expected walk_speed: 0.2 in upgraded file, got: %s", string(diskData))
	}

	reloaded, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("reloading upgraded config failed: %v", err)
	}
	if reloaded.Version != CurrentConfigVersion {
		t.Errorf("expected upgraded version %d on disk, got %d", CurrentConfigVersion, reloaded.Version)
	}
}

func TestLoadConfig_Version1(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	rawV1 := `{
  "version": 1,
  "superuser": "Admin",
  "server": {
    "host": "192.168.1.100",
    "port": 19132
  }
}`
	if err := os.WriteFile(configPath, []byte(rawV1), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	cfg, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if cfg.Version != CurrentConfigVersion {
		t.Errorf("expected version %d, got %d", CurrentConfigVersion, cfg.Version)
	}
	if cfg.Superuser != "Admin" {
		t.Errorf("expected superuser Admin, got %s", cfg.Superuser)
	}
}

func TestSaveConfig_SetsVersion(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	var cfg Config
	cfg.Server.Host = "localhost"

	if err := SaveConfig(configPath, cfg); err != nil {
		t.Fatalf("SaveConfig failed: %v", err)
	}

	reloaded, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if reloaded.Version != CurrentConfigVersion {
		t.Errorf("expected saved version %d, got %d", CurrentConfigVersion, reloaded.Version)
	}
}

func TestLoadConfig_TOML(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.toml")

	rawTOML := `version = 1
superuser = "Arie1906"
free-mem-after-join = true

[server]
host = "127.0.0.1"
port = 19132

[behaviour]
walk-speed = 0.18
render-distance = 2
`
	if err := os.WriteFile(configPath, []byte(rawTOML), 0644); err != nil {
		t.Fatalf("failed to write TOML test file: %v", err)
	}

	cfg, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig for TOML failed: %v", err)
	}

	if cfg.Version != CurrentConfigVersion {
		t.Errorf("expected version %d, got %d", CurrentConfigVersion, cfg.Version)
	}
	if cfg.Superuser != "Arie1906" {
		t.Errorf("expected superuser Arie1906, got %s", cfg.Superuser)
	}
	if !FreeMemAfterJoinOn(cfg) {
		t.Error("expected FreeMemAfterJoinOn to be true")
	}
	if cfg.Behaviour.WalkSpeed != 0.18 {
		t.Errorf("expected walkSpeed 0.18, got %f", cfg.Behaviour.WalkSpeed)
	}
	if cfg.Behaviour.RenderDistance != 2 {
		t.Errorf("expected renderDistance 2, got %d", cfg.Behaviour.RenderDistance)
	}

	// Verify saving back to TOML
	if err := SaveConfig(configPath, cfg); err != nil {
		t.Fatalf("SaveConfig to TOML failed: %v", err)
	}
	reloaded, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("reloading saved TOML failed: %v", err)
	}
	if reloaded.Superuser != "Arie1906" {
		t.Errorf("expected reloaded superuser Arie1906, got %s", reloaded.Superuser)
	}
}

func TestLoadConfig_V1toV2Migration(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config_v1.json")

	// Legacy v1 config with "target" and legacy embedded "skin"
	rawV1 := `{
  "version": 1,
  "superuser": "TesterV1",
  "server": {
    "host": "127.0.0.1",
    "port": 19132
  },
  "target": {
    "X": 100,
    "Y": 64,
    "Z": -200
  },
  "skin": {
    "type": "slim",
    "path": "skin/steve.png"
  }
}`
	if err := os.WriteFile(configPath, []byte(rawV1), 0644); err != nil {
		t.Fatalf("failed to write v1 config: %v", err)
	}

	cfg, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig failed for v1 config: %v", err)
	}

	if cfg.Version != CurrentConfigVersion {
		t.Errorf("expected migrated version %d, got %d", CurrentConfigVersion, cfg.Version)
	}
	if cfg.SkinFile != "data/skin.json" {
		t.Errorf("expected skin_file to be data/skin.json, got %s", cfg.SkinFile)
	}

	// Verify migrated file content on disk has CurrentConfigVersion and clean snake_case layout
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read migrated file: %v", err)
	}
	if !strings.Contains(string(data), `"version": 4`) {
		t.Errorf("expected file on disk to be updated to version 4, got: %s", string(data))
	}
	if strings.Contains(string(data), `"target"`) {
		t.Errorf("expected target to be removed from disk, got: %s", string(data))
	}
}

func TestLoadConfig_V2CamelCaseMigration(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config_v2_legacy.json")

	rawV2Legacy := `{
  "version": 2,
  "superuser": "TesterV2",
  "server": {
    "host": "127.0.0.1",
    "port": 19132
  },
  "behaviour": {
    "reconnectBaseDelayMs": 3000,
    "walkSpeed": 0.25,
    "renderDistance": 6,
    "serverStallThresholdMs": 300
  },
  "mine": {
    "timeout_sec": 7.5
  }
}`
	if err := os.WriteFile(configPath, []byte(rawV2Legacy), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	cfg, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if cfg.Behaviour.WalkSpeed != 0.25 {
		t.Errorf("expected walk_speed 0.25, got %f", cfg.Behaviour.WalkSpeed)
	}
	if cfg.Behaviour.RenderDistance != 6 {
		t.Errorf("expected render_distance 6, got %d", cfg.Behaviour.RenderDistance)
	}
	if cfg.Behaviour.ReconnectBaseDelayMs != 3000 {
		t.Errorf("expected reconnect_base_delay_ms 3000, got %d", cfg.Behaviour.ReconnectBaseDelayMs)
	}
	if cfg.Behaviour.ServerStallThresholdMs != 300 {
		t.Errorf("expected server_stall_threshold_ms 300, got %d", cfg.Behaviour.ServerStallThresholdMs)
	}
	if cfg.Behaviour.Mining.TimeoutSec != 7.5 {
		t.Errorf("expected behaviour.mining.timeout_sec 7.5, got %f", cfg.Behaviour.Mining.TimeoutSec)
	}

	// Verify the disk file was migrated to snake_case layout
	migratedBytes, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read migrated file: %v", err)
	}
	s := string(migratedBytes)
	if strings.Contains(s, "walkSpeed") || strings.Contains(s, "reconnectBaseDelayMs") {
		t.Errorf("expected camelCase keys to be migrated away, got: %s", s)
	}
	if strings.Contains(s, `"mine":`) {
		t.Errorf("expected legacy 'mine' key to be migrated away, got: %s", s)
	}
	if !strings.Contains(s, `"mining": {`) && !strings.Contains(s, `"mining":`) {
		t.Errorf("expected 'mining' section in migrated file, got: %s", s)
	}
	if !strings.Contains(s, `"timeout_sec": 7.5`) {
		t.Errorf("expected timeout_sec: 7.5 in migrated file, got: %s", s)
	}
	if !strings.Contains(s, `"walk_speed": 0.25`) {
		t.Errorf("expected walk_speed in migrated file, got: %s", s)
	}
	if !strings.Contains(s, `"render_distance": 6`) {
		t.Errorf("expected render_distance in migrated file, got: %s", s)
	}
}

func TestLogToFile_DefaultAndOverrides(t *testing.T) {
	// 1. Default when nil should be true
	var cfgDefault Config
	if !LogToFileOn(cfgDefault) {
		t.Errorf("expected default LogToFileOn to be true")
	}

	// 2. Explicitly false
	f := false
	cfgFalse := Config{LogToFile: &f}
	if LogToFileOn(cfgFalse) {
		t.Errorf("expected LogToFileOn to be false when explicitly false")
	}

	// 3. Explicitly true
	tr := true
	cfgTrue := Config{LogToFile: &tr}
	if !LogToFileOn(cfgTrue) {
		t.Errorf("expected LogToFileOn to be true when explicitly true")
	}
}

func TestResolveSkinConfig_DirectPNGAndJSON(t *testing.T) {
	tmpDir := t.TempDir()

	// 1. Test direct .png resolution
	testPNG := filepath.Join(tmpDir, "custom.png")
	if err := os.WriteFile(testPNG, []byte("fake-png-data"), 0644); err != nil {
		t.Fatalf("failed to write test png: %v", err)
	}

	defaultSave := filepath.Join(tmpDir, "data", "skin.json")
	scPNG, savePathPNG, err := ResolveSkinConfig(testPNG, defaultSave, SkinConfig{})
	if err != nil {
		t.Fatalf("unexpected error resolving direct PNG: %v", err)
	}
	if scPNG.Path != testPNG {
		t.Errorf("expected skin path %s, got %s", testPNG, scPNG.Path)
	}
	if scPNG.Type != "slim" {
		t.Errorf("expected default type slim, got %s", scPNG.Type)
	}
	if savePathPNG != defaultSave {
		t.Errorf("expected save path %s, got %s", defaultSave, savePathPNG)
	}

	// 2. Test JSON config resolution
	testJSON := filepath.Join(tmpDir, "skin_profile.json")
	if err := SaveSkin(testJSON, SkinConfig{Type: "normal", Path: "steve.png"}); err != nil {
		t.Fatalf("failed to save test json: %v", err)
	}

	scJSON, savePathJSON, err := ResolveSkinConfig(testJSON, defaultSave, SkinConfig{})
	if err != nil {
		t.Fatalf("unexpected error resolving JSON config: %v", err)
	}
	if scJSON.Type != "normal" || scJSON.Path != "steve.png" {
		t.Errorf("unexpected skin config from JSON: %+v", scJSON)
	}
	if savePathJSON != testJSON {
		t.Errorf("expected save path to match input json %s, got %s", testJSON, savePathJSON)
	}

	// 3. Test legacy fallback when target and defaultSave are missing
	missingDefault := filepath.Join(tmpDir, "non_existent", "skin.json")
	legacy := SkinConfig{Type: "wide", Path: "legacy.png"}
	scLegacy, savePathLegacy, err := ResolveSkinConfig("", missingDefault, legacy)
	if err != nil {
		t.Fatalf("unexpected error with legacy fallback: %v", err)
	}
	if scLegacy.Path != "legacy.png" || scLegacy.Type != "wide" {
		t.Errorf("expected legacy skin config, got %+v", scLegacy)
	}
	if savePathLegacy != missingDefault {
		t.Errorf("expected save path %s, got %s", missingDefault, savePathLegacy)
	}
}

func TestFeatureToggleDefaults(t *testing.T) {
	cfg := Config{}
	if !PaletteLoadOn(cfg) {
		t.Error("palette_load should default to true")
	}
	if ChunkLoadOn(cfg) {
		t.Error("chunk_load should default to false")
	}
	if !PathfindingAutoLoadOn(cfg) {
		t.Error("pathfinding.auto_load should default to true")
	}
	if PathfindingAllowDiagonalsOn(cfg) {
		t.Error("pathfinding.allow_diagonals should default to false")
	}
	if !PathfindingAllowDropsOn(cfg) {
		t.Error("pathfinding.allow_drops should default to true")
	}
}

func TestPathfindingConfigParsingAndWeights(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")
	raw := `{
  "version": 2,
  "superuser": "Tester",
  "server": {"host": "127.0.0.1", "port": 19132},
  "behaviour": {
    "palette_load": false,
    "chunk_load": true,
    "pathfinding": {
      "auto_load": true,
      "max_nodes": 900,
      "timeout_ms": 120,
      "allow_diagonals": true,
      "allow_drops": false,
      "weights": {"step_up": 2.5, "water_penalty": 0.35, "vertical": 3}
    }
  }
}`
	if err := os.WriteFile(configPath, []byte(raw), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}
	cfg, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if PaletteLoadOn(cfg) || !ChunkLoadOn(cfg) || !PathfindingAutoLoadOn(cfg) {
		t.Fatalf("unexpected feature toggles: palette=%v chunk=%v auto=%v",
			PaletteLoadOn(cfg), ChunkLoadOn(cfg), PathfindingAutoLoadOn(cfg))
	}
	pf := cfg.Behaviour.Pathfinding
	if pf.MaxNodes != 900 || pf.TimeoutMs != 120 {
		t.Fatalf("unexpected search limits: %+v", pf)
	}
	if !PathfindingAllowDiagonalsOn(cfg) || PathfindingAllowDropsOn(cfg) {
		t.Fatalf("unexpected move toggles: diagonals=%v drops=%v",
			PathfindingAllowDiagonalsOn(cfg), PathfindingAllowDropsOn(cfg))
	}

	w := pf.Weights.Sanitized()
	d := DefaultPathfindingWeights()
	if w.StepUp != 2.5 || w.Vertical != 3 {
		t.Errorf("explicit weights were not kept: %+v", w)
	}
	if w.WalkCardinal != d.WalkCardinal || w.Drop2 != d.Drop2 {
		t.Errorf("unset weights should fall back to defaults: %+v", w)
	}
	if w.WaterPenalty != 0.35 {
		t.Errorf("explicit water penalty should be kept, got %v", w.WaterPenalty)
	}
}

func TestNearestPlayerScanTicksConfig(t *testing.T) {
	var zero Config
	if got := zero.NearestPlayerScanTicks(); got != DefaultNearestPlayerScanTicks {
		t.Fatalf("zero Config.NearestPlayerScanTicks() = %d, want %d", got, DefaultNearestPlayerScanTicks)
	}

	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")
	rawDefault := `{
  "version": 2,
  "server": { "host": "127.0.0.1", "port": 19132 }
}`
	if err := os.WriteFile(configPath, []byte(rawDefault), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}
	cfg, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if cfg.Behaviour.NearestPlayerScanTicks != DefaultNearestPlayerScanTicks || cfg.NearestPlayerScanTicks() != DefaultNearestPlayerScanTicks {
		t.Fatalf("expected default %d, got field=%d method=%d",
			DefaultNearestPlayerScanTicks, cfg.Behaviour.NearestPlayerScanTicks, cfg.NearestPlayerScanTicks())
	}

	rawCustom := `{
  "version": 2,
  "server": { "host": "127.0.0.1", "port": 19132 },
  "behaviour": { "nearest_player_scan_ticks": 1 }
}`
	if err := os.WriteFile(configPath, []byte(rawCustom), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}
	cfg, err = LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if cfg.NearestPlayerScanTicks() != 1 {
		t.Fatalf("expected custom nearest_player_scan_ticks=1, got %d", cfg.NearestPlayerScanTicks())
	}
}

func TestDedupBotReplyConfig(t *testing.T) {
	var zero Config
	if !DedupBotReplyOn(zero) {
		t.Fatalf("expected DedupBotReplyOn(zero) to default to true")
	}
	f := false
	zero.Behaviour.DedupBotReply = &f
	if DedupBotReplyOn(zero) {
		t.Fatalf("expected DedupBotReplyOn to return false when explicitly disabled")
	}
}

func TestLoadConfig_DefaultKeywords(t *testing.T) {
	tmpDir := t.TempDir()

	// JSON with "default", "def", and "~" (plus superuser literally "def" preserved)
	jsonPath := filepath.Join(tmpDir, "config.json")
	rawJSON := `{
  "version": 2,
  "superuser": "def",
  "server": { "host": "127.0.0.1", "port": 19132 },
  "behaviour": {
    "walk_speed": "default",
    "nearest_player_scan_ticks": "~",
    "dedup_bot_reply": "def",
    "pathfinding": {
      "allow_diagonals": "~",
      "weights": { "step_up": "default" }
    },
    "mining": { "timeout_sec": "def" }
  }
}`
	if err := os.WriteFile(jsonPath, []byte(rawJSON), 0644); err != nil {
		t.Fatalf("write json: %v", err)
	}
	cfg, err := LoadConfig(jsonPath)
	if err != nil {
		t.Fatalf("LoadConfig JSON failed: %v", err)
	}
	if cfg.Superuser != "def" {
		t.Fatalf("expected string superuser 'def' preserved, got %q", cfg.Superuser)
	}
	if cfg.Behaviour.WalkSpeed != 0.15 || cfg.NearestPlayerScanTicks() != DefaultNearestPlayerScanTicks || cfg.Behaviour.Mining.TimeoutSec != 3.0 {
		t.Fatalf("unexpected defaults from JSON keywords: walk=%v scan=%d timeout=%v",
			cfg.Behaviour.WalkSpeed, cfg.NearestPlayerScanTicks(), cfg.Behaviour.Mining.TimeoutSec)
	}
	if !DedupBotReplyOn(cfg) || PathfindingAllowDiagonalsOn(cfg) {
		t.Fatalf("unexpected bool defaults: dedup=%v diag=%v", DedupBotReplyOn(cfg), PathfindingAllowDiagonalsOn(cfg))
	}

	// TOML with "default", "def", and "~"
	tomlPath := filepath.Join(tmpDir, "config.toml")
	rawTOML := `version = 2
superuser = "Tester"

[server]
host = "127.0.0.1"
port = 19132

[behaviour]
walk-speed = "~"
nearest-player-scan-ticks = "def"
dedup-bot-reply = "default"
`
	if err := os.WriteFile(tomlPath, []byte(rawTOML), 0644); err != nil {
		t.Fatalf("write toml: %v", err)
	}
	tcfg, err := LoadConfig(tomlPath)
	if err != nil {
		t.Fatalf("LoadConfig TOML failed: %v", err)
	}
	if tcfg.Behaviour.WalkSpeed != 0.15 || tcfg.NearestPlayerScanTicks() != DefaultNearestPlayerScanTicks || !DedupBotReplyOn(tcfg) {
		t.Fatalf("unexpected defaults from TOML keywords: walk=%v scan=%d dedup=%v",
			tcfg.Behaviour.WalkSpeed, tcfg.NearestPlayerScanTicks(), DedupBotReplyOn(tcfg))
	}
}

func TestDebugDumpPacketTextConfig(t *testing.T) {
	var zero Config
	if DebugDumpPacketTextOn(zero) {
		t.Fatalf("expected DebugDumpPacketTextOn(zero) to default to false")
	}
	on := true
	zero.Debug.Dump.Packet.Text = &on
	if !DebugDumpPacketTextOn(zero) {
		t.Fatalf("expected DebugDumpPacketTextOn to return true when enabled")
	}
}

func TestLoadConfig_V2toV3MiningMigration(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config_v2.json")
	raw := `{
  "version": 2,
  "server": { "host": "127.0.0.1", "port": 19132 },
  "mining": { "timeout_sec": 10 }
}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0644); err != nil {
		t.Fatalf("write v2 config: %v", err)
	}
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig v2 failed: %v", err)
	}
	if cfg.Version != CurrentConfigVersion {
		t.Fatalf("expected migrated version %d, got %d", CurrentConfigVersion, cfg.Version)
	}
	if cfg.Behaviour.Mining.TimeoutSec != 10 {
		t.Fatalf("expected behaviour.mining.timeout_sec=10, got %v", cfg.Behaviour.Mining.TimeoutSec)
	}
}

func TestLoadConfig_V3toV4NoteFloorMigration(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config_v3.json")
	raw := `{
  "version": 3,
  "server": { "host": "127.0.0.1", "port": 19132 },
  "behaviour": {
    "notefloor_mode": "multiple",
    "notefloor_sync_tick": true,
    "notefloor_expand": true
  }
}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0644); err != nil {
		t.Fatalf("write v3 config: %v", err)
	}
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig v3 failed: %v", err)
	}
	if cfg.Version != 4 {
		t.Fatalf("expected migrated version 4, got %d", cfg.Version)
	}
	if NoteFloorMode(cfg) != "multiple" || !NoteFloorSyncTickOn(cfg) || !NoteFloorExpandOn(cfg) {
		t.Fatalf("unexpected migrated notefloor config: %+v", cfg.Behaviour.NoteFloor)
	}
	if NoteFloorLayout(cfg) != "v1" {
		t.Fatalf("expected default layout v1, got %q", NoteFloorLayout(cfg))
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read migrated v4 config: %v", err)
	}
	s := string(data)
	if strings.Contains(s, "notefloor_mode") || strings.Contains(s, "notefloor_sync_tick") || strings.Contains(s, "notefloor_expand") {
		t.Fatalf("expected legacy flat notefloor_* keys to be removed, got:\n%s", s)
	}
	if !strings.Contains(s, `"notefloor"`) {
		t.Fatalf("expected grouped behaviour.notefloor section, got:\n%s", s)
	}
}

func TestDebugDumpPacketSubChunkRequestAndSilentLogsConfig(t *testing.T) {
	var zero Config
	if DebugDumpPacketSubChunkRequestOn(zero) {
		t.Fatalf("expected DebugDumpPacketSubChunkRequestOn(zero) to default to false")
	}
	if PathfindingSilentLogsOn(zero) {
		t.Fatalf("expected PathfindingSilentLogsOn(zero) to default to false")
	}
	on := true
	zero.Debug.Dump.Packet.SubChunkRequest = &on
	zero.Behaviour.Pathfinding.SilentLogs = &on
	if !DebugDumpPacketSubChunkRequestOn(zero) {
		t.Fatalf("expected DebugDumpPacketSubChunkRequestOn to return true when enabled")
	}
	if !PathfindingSilentLogsOn(zero) {
		t.Fatalf("expected PathfindingSilentLogsOn to return true when enabled")
	}
}

func TestDebugDumpPacketLocationAndBlockEventConfig(t *testing.T) {
	var zero Config
	if DebugDumpPacketPlayerLocationOn(zero) || DebugDumpPacketLocatorBarOn(zero) || DebugDumpPacketBlockEventOn(zero) {
		t.Fatalf("expected player_location, locator_bar, and block_event debug dumps to default to false")
	}
	on := true
	zero.Debug.Dump.Packet.PlayerLocation = &on
	zero.Debug.Dump.Packet.LocatorBar = &on
	zero.Debug.Dump.Packet.BlockEvent = &on
	if !DebugDumpPacketPlayerLocationOn(zero) || !DebugDumpPacketLocatorBarOn(zero) || !DebugDumpPacketBlockEventOn(zero) {
		t.Fatalf("expected player_location, locator_bar, and block_event debug dumps to return true when enabled")
	}
}
