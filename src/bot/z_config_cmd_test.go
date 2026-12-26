package bot

import (
	"path/filepath"
	"strings"
	"testing"

	"bebot/src/config"
)

func TestConfigCmdGetSetAndPersist(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.Config{
		Version: config.CurrentConfigVersion,
		Server: struct {
			Host string `json:"host" toml:"host"`
			Port int    `json:"port" toml:"port"`
		}{Host: "127.0.0.1", Port: 19132},
	}
	if err := config.SaveConfig(cfgPath, cfg); err != nil {
		t.Fatalf("SaveConfig failed: %v", err)
	}

	var replies []string
	b := &Bot{
		cfg:         cfg,
		savedCfg:    cfg,
		configPath:  cfgPath,
		fromConsole: true,
		testReplyHook: func(msg string) {
			replies = append(replies, msg)
		},
	}

	b.command("cfg behaviour.mining.timeout_sec 20")
	if b.cfg.Behaviour.Mining.TimeoutSec != 20 {
		t.Fatalf("expected Behaviour.Mining.TimeoutSec=20, got %v", b.cfg.Behaviour.Mining.TimeoutSec)
	}

	b.command("cfg list")
	if !strings.Contains(replies[len(replies)-1], "behaviour.mining.timeout_sec = 20 *") {
		t.Fatalf("expected unsaved change to be marked with *, got %q", replies[len(replies)-1])
	}

	b.command("config behavior.pathfinding.allow_diagonals false")
	if config.PathfindingAllowDiagonalsOn(b.cfg) {
		t.Fatalf("expected AllowDiagonals=false")
	}

	b.command("cfg behaviour.mining.timeout_sec")
	if replies[len(replies)-1] != "[Config] behaviour.mining.timeout_sec = 20 *" {
		t.Fatalf("unexpected get reply: %q", replies[len(replies)-1])
	}

	b.command("cfg save")
	if !strings.Contains(replies[len(replies)-1], "Saved to") {
		t.Fatalf("expected save confirmation, got %q", replies[len(replies)-1])
	}

	reloaded, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if reloaded.Behaviour.Mining.TimeoutSec != 20 || config.PathfindingAllowDiagonalsOn(reloaded) {
		t.Fatalf("persisted config mismatch: timeout=%v diagonals=%v", reloaded.Behaviour.Mining.TimeoutSec, config.PathfindingAllowDiagonalsOn(reloaded))
	}

	b.command("cfg list")
	if !strings.Contains(replies[len(replies)-1], "behaviour.mining.timeout_sec = 20") {
		t.Fatalf("expected cfg list to include behaviour.mining.timeout_sec, got %q", replies[len(replies)-1])
	}
	if !strings.Contains(replies[len(replies)-1], "behaviour.dedup_bot_reply = <default: true>") {
		t.Fatalf("expected <default: true> for unset dedup_bot_reply, got %q", replies[len(replies)-1])
	}
	if !strings.Contains(replies[len(replies)-1], "behaviour.chunk_load = <default: false>") {
		t.Fatalf("expected <default: false> for unset chunk_load, got %q", replies[len(replies)-1])
	}
	if !strings.Contains(replies[len(replies)-1], "behaviour.pathfinding.silent_logs = <default: false>") {
		t.Fatalf("expected <default: false> for unset silent_logs, got %q", replies[len(replies)-1])
	}
	if !strings.Contains(replies[len(replies)-1], "debug.dump.packet.sub_chunk_request = <default: false>") {
		t.Fatalf("expected <default: false> for unset sub_chunk_request, got %q", replies[len(replies)-1])
	}
	for _, k := range []string{
		"debug.dump.packet.player_location = <default: false>",
		"debug.dump.packet.locator_bar = <default: false>",
		"debug.dump.packet.block_event = <default: false>",
	} {
		if !strings.Contains(replies[len(replies)-1], k) {
			t.Fatalf("expected %q in cfg list, got %q", k, replies[len(replies)-1])
		}
	}

	// Reset fields via magic keywords "~", "default", "def"
	b.command("cfg behaviour.dedup_bot_reply false")
	b.command("cfg behaviour.dedup_bot_reply ~")
	if b.cfg.Behaviour.DedupBotReply != nil || replies[len(replies)-1] != "[Config] behaviour.dedup_bot_reply = <default: true>" {
		t.Fatalf("expected ~ to reset dedup_bot_reply to nil/<default: true>, got ptr=%v reply=%q", b.cfg.Behaviour.DedupBotReply, replies[len(replies)-1])
	}
	b.command("cfg behaviour.mining.timeout_sec default")
	if b.cfg.Behaviour.Mining.TimeoutSec != 3.0 {
		t.Fatalf("expected behaviour.mining.timeout_sec default=3.0, got %v", b.cfg.Behaviour.Mining.TimeoutSec)
	}
	b.command("cfg behaviour.nearest_player_scan_ticks 12")
	b.command("cfg behaviour.nearest_player_scan_ticks def")
	if b.cfg.Behaviour.NearestPlayerScanTicks != config.DefaultNearestPlayerScanTicks {
		t.Fatalf("expected def to reset nearest_player_scan_ticks to %d, got %d", config.DefaultNearestPlayerScanTicks, b.cfg.Behaviour.NearestPlayerScanTicks)
	}
}
