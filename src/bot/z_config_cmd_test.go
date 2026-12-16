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

	var replies []string
	b := &Bot{
		cfg:         cfg,
		configPath:  cfgPath,
		fromConsole: true,
		testReplyHook: func(msg string) {
			replies = append(replies, msg)
		},
	}

	b.command("cfg mining.timeout_sec 20")
	if b.cfg.Mining.TimeoutSec != 20 {
		t.Fatalf("expected Mining.TimeoutSec=20, got %v", b.cfg.Mining.TimeoutSec)
	}
	if !strings.Contains(replies[len(replies)-1], "(saved)") {
		t.Fatalf("expected saved confirmation, got %q", replies[len(replies)-1])
	}

	b.command("config behaviour.pathfinding.allow_diagonals false")
	if config.PathfindingAllowDiagonalsOn(b.cfg) {
		t.Fatalf("expected AllowDiagonals=false")
	}

	b.command("cfg mining.timeout_sec")
	if replies[len(replies)-1] != "[Config] mining.timeout_sec = 20" {
		t.Fatalf("unexpected get reply: %q", replies[len(replies)-1])
	}

	reloaded, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if reloaded.Mining.TimeoutSec != 20 || config.PathfindingAllowDiagonalsOn(reloaded) {
		t.Fatalf("persisted config mismatch: timeout=%v diagonals=%v", reloaded.Mining.TimeoutSec, config.PathfindingAllowDiagonalsOn(reloaded))
	}

	b.command("cfg list")
	if !strings.Contains(replies[len(replies)-1], "mining.timeout_sec = 20") {
		t.Fatalf("expected cfg list to include mining.timeout_sec, got %q", replies[len(replies)-1])
	}
	if !strings.Contains(replies[len(replies)-1], "behaviour.dedup_bot_reply = <default: true>") {
		t.Fatalf("expected <default: true> for unset dedup_bot_reply, got %q", replies[len(replies)-1])
	}
	if !strings.Contains(replies[len(replies)-1], "behaviour.chunk_load = <default: false>") {
		t.Fatalf("expected <default: false> for unset chunk_load, got %q", replies[len(replies)-1])
	}
}
