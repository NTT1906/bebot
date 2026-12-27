package bot

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"bebot/src/config"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

func TestParseArgs(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected []string
	}{
		{
			name:     "simple unquoted",
			input:    "bebot move 100 64 -200",
			expected: []string{"bebot", "move", "100", "64", "-200"},
		},
		{
			name:     "quoted emote name",
			input:    `bebot emote "hello world"`,
			expected: []string{"bebot", "emote", "hello world"},
		},
		{
			name:     "single quotes",
			input:    `bebot emote 'hello world'`,
			expected: []string{"bebot", "emote", "hello world"},
		},
		{
			name:     "emote add with quotes and uuid",
			input:    `bebot emote add "my dance" c1819d2b-c8c3-4d69-b5f7-66a7b370605a`,
			expected: []string{"bebot", "emote", "add", "my dance", "c1819d2b-c8c3-4d69-b5f7-66a7b370605a"},
		},
		{
			name:     "multiple spaces and trailing space",
			input:    `  bebot   emote   list  `,
			expected: []string{"bebot", "emote", "list"},
		},
		{
			name:     "escaped quote inside quotes",
			input:    `bebot say "hello \"world\""`,
			expected: []string{"bebot", "say", `hello "world"`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseArgs(tt.input)
			if !reflect.DeepEqual(got, tt.expected) {
				t.Errorf("parseArgs(%q) = %v, want %v", tt.input, got, tt.expected)
			}
		})
	}
}

func TestHasBotPrefix(t *testing.T) {
	tests := []struct {
		input    string
		expected bool
	}{
		{"!b say hello", true},
		{"!b coords", true},
		{"!bhelp", true},
		{"bebot say hello", true},
		{"bebot: say hello", true},
		{"bebop coords", false},
		{"hello world", false},
		{"!c say hello", false},
	}

	for _, tt := range tests {
		if got := hasBotPrefix(tt.input); got != tt.expected {
			t.Errorf("hasBotPrefix(%q) = %v, want %v", tt.input, got, tt.expected)
		}
	}
}

func TestIsBotTrigger(t *testing.T) {
	tests := []struct {
		input    string
		expected bool
	}{
		{"!b", true},
		{"!b:", true},
		{"!bebot", true},
		{"bebot", true},
		{"bebot:", true},
		{"bebop", false},
		{"other", false},
	}

	for _, tt := range tests {
		if got := isBotTrigger(tt.input); got != tt.expected {
			t.Errorf("isBotTrigger(%q) = %v, want %v", tt.input, got, tt.expected)
		}
	}
}

func TestHandleTextPacketSuperuser(t *testing.T) {
	cases := []struct {
		name string
		pkt  *packet.Text
	}{
		{
			name: "TextTypeChat",
			pkt: &packet.Text{
				TextType:   packet.TextTypeChat,
				SourceName: "Arie1906",
				Message:    "!b spin stop",
			},
		},
		{
			name: "TextTypeWhisper",
			pkt: &packet.Text{
				TextType:   packet.TextTypeWhisper,
				SourceName: "Arie1906",
				Message:    "bebot spin stop",
			},
		},
		{
			name: "TextTypeTranslation whisper",
			pkt: &packet.Text{
				TextType:   packet.TextTypeTranslation,
				Message:    "%commands.message.display.incoming",
				Parameters: []string{"Arie1906", "!b spin stop"},
			},
		},
		{
			name: "TextTypeTranslation chat",
			pkt: &packet.Text{
				TextType:   packet.TextTypeTranslation,
				Message:    "chat.type.text",
				Parameters: []string{"Arie1906", "bebot spin stop"},
			},
		},
		{
			name: "TextTypeRaw angle-bracket chat",
			pkt: &packet.Text{
				TextType: packet.TextTypeRaw,
				Message:  "<Arie1906> !b spin stop",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ch := make(chan string, 1)
			b := &Bot{
				cfg: config.Config{Superuser: "Arie1906"},
				testReplyHook: func(msg string) {
					select {
					case ch <- msg:
					default:
					}
				},
			}
			b.handleTextPacket(tc.pkt)
			select {
			case got := <-ch:
				if got == "" {
					t.Fatalf("expected non-empty reply")
				}
			case <-time.After(500 * time.Millisecond):
				t.Fatalf("timed out waiting for superuser command reply")
			}
		})
	}
}

func TestHandleChatPacketSuperuser(t *testing.T) {
	ch := make(chan string, 1)
	b := &Bot{
		cfg: config.Config{Superuser: "Arie1906"},
		testReplyHook: func(msg string) {
			select {
			case ch <- msg:
			default:
			}
		},
	}
	b.handleChatPacket(&packet.Chat{
		SignedChat: protocol.SignedChat{
			AuthorName: "Arie1906",
			ScanText:   "!b spin stop",
		},
	})
	select {
	case got := <-ch:
		if got == "" {
			t.Fatalf("expected non-empty reply")
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("timed out waiting for superuser Managed Chat command reply")
	}
}

func TestCmdUsage(t *testing.T) {
	var replies []string
	b := &Bot{
		fromConsole: true,
		testReplyHook: func(msg string) {
			replies = append(replies, msg)
		},
	}
	b.command("cmd")
	if len(replies) != 1 || replies[0] != "Usage: cmd <minecraft command>" {
		t.Fatalf("unexpected replies: %v", replies)
	}
}

func TestIsOwnEcho(t *testing.T) {
	b := &Bot{
		cfg:     config.Config{},
		botName: "Bebot",
	}
	if !b.isOwnEcho("", "* Bebot | rejoin / reconnect - reconnect to server") {
		t.Fatalf("expected /me echo to be detected as own echo")
	}
	if !b.isOwnEcho("Bebot", "hi") {
		t.Fatalf("expected <Bebot> chat echo to be detected as own echo")
	}
	if b.isOwnEcho("Arie1906", "hi") {
		t.Fatalf("did not expect other player's chat to be treated as own echo")
	}

	disabled := false
	b.cfg.Behaviour.DedupBotReply = &disabled
	if b.isOwnEcho("Bebot", "hi") || b.isOwnEcho("", "* Bebot | hi") {
		t.Fatalf("expected isOwnEcho to return false when dedup_bot_reply=false")
	}
}

func TestStatusCmd(t *testing.T) {
	var replies []string
	b := &Bot{
		pos:         mgl32.Vec3{10.5, 64.0, -20.5},
		lastHealth:  18,
		healthKnown: true,
		hunger:      16.5,
		hungerKnown: true,
		sneaking:    true,
		hasteLevel:  2,
		players:     map[string]player{"Arie1906": {name: "Arie1906"}},
		fromConsole: true,
		testReplyHook: func(msg string) {
			replies = append(replies, msg)
		},
	}
	b.cfg.Behaviour.WalkSpeed = 0.20

	b.command("status")
	if len(replies) != 2 {
		t.Fatalf("expected 2 status lines, got %d: %v", len(replies), replies)
	}
	joined := strings.Join(replies, "\n")
	for _, want := range []string{
		"mode=idle",
		"pos=(10.5, 64.0, -20.5)",
		"gm=survival",
		"players=1",
		"health=18/20",
		"hunger=16.5/20",
		"speed=0.20 b/t (4.0 b/s)",
		"flags=sneaking",
		"haste=2",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in status output, got:\n%s", want, joined)
		}
	}
}

func TestPendingSayQueue(t *testing.T) {
	var b Bot
	id1 := uuid.New()
	id2 := uuid.New()
	b.enqueuePendingSayLocked(pendingSay{id: id1, text: "line1", target: "Arie1906"})
	b.enqueuePendingSayLocked(pendingSay{id: id2, text: "line2", target: "Arie1906"})

	// Out-of-order UUID match pops the exact entry.
	got2, ok := b.popPendingSayLocked(id2)
	if !ok || got2.text != "line2" {
		t.Fatalf("expected line2 by UUID, got ok=%v %+v", ok, got2)
	}
	// Nil UUID falls back to FIFO head.
	got1, ok := b.popPendingSayLocked(uuid.Nil)
	if !ok || got1.text != "line1" {
		t.Fatalf("expected line1 by FIFO fallback, got ok=%v %+v", ok, got1)
	}
	if _, ok := b.popPendingSayLocked(uuid.Nil); ok {
		t.Fatalf("expected empty queue")
	}
}

func TestSplitReplyLine(t *testing.T) {
	long := "[NoteFloor] Instruments: harp(0, under=any/dirt) x12 [3,5,6,7,8,10,11,12,14,15,17,18] | bass(1, under=wood/planks) x12 [0,3,4,5,6,7,8,10,11,12,13,15] | basedrum(2, under=stone) x2 [6,22] | snare(3, under=sand/gravel) x1 [6] | hat(4, under=glass) x4 [4,7,9,13] | guitar(5, under=wool) x11 [10,12,14,15,17,18,19,20,22,23,24] | flute(6, under=clay) x14 [0,3,5,6,7,8,10,11,12,14,15,17,18,19] | bell(7, under=gold_block) x8 [3,5,6,7,10,12,15,19] | pling(15, under=glowstone) x17 [0,2,3,5,6,7,8,10,11,12,13,14,15,17,19,20,22]"
	chunks := splitReplyLine(long, 240)
	if len(chunks) < 3 {
		t.Fatalf("expected at least 3 chunks, got %d", len(chunks))
	}
	for i, c := range chunks {
		if len(c) > 240 {
			t.Fatalf("chunk %d exceeds 240 bytes (%d): %q", i, len(c), c)
		}
	}
}
