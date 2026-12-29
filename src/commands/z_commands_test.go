package commands

import (
	"strings"
	"testing"

	"bebot/src/config"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

type stubBotAPI struct {
	replies []string
}

func (s *stubBotAPI) Reply(msg string)                         { s.replies = append(s.replies, msg) }
func (s *stubBotAPI) ActualAirRID() uint32                     { return 0 }
func (s *stubBotAPI) ServerUseHashes() bool                    { return true }
func (s *stubBotAPI) IsAirRuntimeID(rid uint32) bool           { return rid == 0 }
func (s *stubBotAPI) LoadPalette() (int, string, error)        { return 10, "1.26.71", nil }
func (s *stubBotAPI) UnloadPalette()                           {}
func (s *stubBotAPI) PaletteStatus() (bool, int, string)       { return false, 0, "" }
func (s *stubBotAPI) ResolveBlockName(uint32) (string, bool)   { return "", false }
func (s *stubBotAPI) ResolveBlockRID(string) (uint32, bool)    { return 0, false }
func (s *stubBotAPI) EnableChunkWindow() (int, int, protocol.SubChunkPos) {
	return 27, 0, protocol.SubChunkPos{}
}
func (s *stubBotAPI) DisableChunkWindow()                      {}
func (s *stubBotAPI) ChunkStatus() (bool, int, protocol.SubChunkPos) {
	return false, 0, protocol.SubChunkPos{}
}
func (s *stubBotAPI) ChunkBlockAt(protocol.BlockPos) (uint32, bool) { return 0, false }
func (s *stubBotAPI) ConfigState() (config.Config, config.Config, string) {
	return config.Config{}, config.Config{}, ""
}
func (s *stubBotAPI) ApplyConfig(config.Config)             {}
func (s *stubBotAPI) MarkConfigSaved(config.Config)         {}
func (s *stubBotAPI) GotoHere(bool)                         {}
func (s *stubBotAPI) GotoPlayer(string, bool)               {}
func (s *stubBotAPI) GotoPos(protocol.BlockPos, bool)       {}
func (s *stubBotAPI) StopPathfind() bool                    { return false }
func (s *stubBotAPI) StartBundleTest(protocol.BlockPos, protocol.BlockPos, int) {}
func (s *stubBotAPI) StopBundleTest()                                           {}

func TestDefaultRegistryDispatch(t *testing.T) {
	stub := &stubBotAPI{}
	if !DefaultRegistry.Dispatch(stub, "help", []string{"notefloor"}) {
		t.Fatalf("expected help command to dispatch")
	}
	if len(stub.replies) == 0 || !strings.Contains(stub.replies[0], "Help: notefloor") {
		t.Fatalf("unexpected help reply: %v", stub.replies)
	}
	if !DefaultRegistry.Dispatch(stub, "help", []string{"nf"}) {
		t.Fatalf("expected help nf alias to dispatch")
	}
	if len(stub.replies) < 2 || !strings.Contains(stub.replies[1], "Help: notefloor") {
		t.Fatalf("unexpected help nf reply: %v", stub.replies)
	}

	if !DefaultRegistry.Dispatch(stub, "palette", []string{"status"}) {
		t.Fatalf("expected palette command to dispatch")
	}
	if !DefaultRegistry.Dispatch(stub, "chunk", []string{"status"}) {
		t.Fatalf("expected chunk command to dispatch")
	}
	if !DefaultRegistry.Dispatch(stub, "block", []string{"lookup", "air"}) {
		t.Fatalf("expected block command to dispatch")
	}
	if DefaultRegistry.Dispatch(stub, "nonexistent_cmd", nil) {
		t.Fatalf("expected unknown command to return false")
	}
}
