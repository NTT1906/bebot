package bot

import (
	"reflect"
	"testing"
	"time"

	"bebot/src/config"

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
		{"bebop coords", true},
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
		{"bebop", true},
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
