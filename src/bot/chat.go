package bot

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
	"unicode"

	"bebot/src/commands"
	"bebot/src/config"

	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

func (b *Bot) say(s string) {
	b.mu.Lock()
	c := b.conn
	name := b.botName
	noOp := b.offlineSayNoOp
	meNoOp := b.offlineMeNoOp
	target := b.commandSender
	if target == "" {
		target = b.cfg.Superuser
	}
	b.mu.Unlock()
	if c == nil {
		log.Println("bebot: not connected; cannot send chat")
		return
	}
	id := c.IdentityData()
	if id.DisplayName != "" {
		name = id.DisplayName
	}
	var err error
	if id.XUID == "" {
		if noOp && meNoOp && target != "" {
			b.whisper(target, s)
			return
		}
		cmdLine := "/say " + s
		if noOp {
			cmdLine = "/me | " + s
		}
		reqUUID := uuid.New()
		b.mu.Lock()
		b.enqueuePendingSayLocked(pendingSay{id: reqUUID, text: s, target: target})
		b.mu.Unlock()
		err = c.WritePacket(&packet.CommandRequest{
			CommandLine: cmdLine,
			CommandOrigin: protocol.CommandOrigin{
				Origin:         protocol.CommandOriginPlayer,
				UUID:           reqUUID,
				PlayerUniqueID: 0,
			},
			Internal: false,
			Version:  "latest",
		})
	} else {
		err = c.WritePacket(&packet.Text{
			TextType:         packet.TextTypeChat,
			NeedsTranslation: false,
			SourceName:       name,
			Message:          s,
			XUID:             id.XUID,
		})
	}
	if err != nil {
		log.Printf("bebot: say write error: %v\n", err)
		return
	}
	if err := c.Flush(); err != nil {
		log.Printf("bebot: say flush error: %v\n", err)
	}
}

func (b *Bot) enqueuePendingSayLocked(ps pendingSay) {
	if len(b.pendingSays) >= 32 {
		b.pendingSays = append([]pendingSay(nil), b.pendingSays[len(b.pendingSays)-31:]...)
	}
	b.pendingSays = append(b.pendingSays, ps)
}

func (b *Bot) popPendingSayByUUIDLocked(id uuid.UUID) (pendingSay, bool) {
	if id == uuid.Nil {
		return pendingSay{}, false
	}
	for i, ps := range b.pendingSays {
		if ps.id == id {
			b.pendingSays = append(b.pendingSays[:i], b.pendingSays[i+1:]...)
			return ps, true
		}
	}
	return pendingSay{}, false
}

func (b *Bot) popPendingSayLocked(id uuid.UUID) (pendingSay, bool) {
	if ps, ok := b.popPendingSayByUUIDLocked(id); ok {
		return ps, true
	}
	if len(b.pendingSays) == 0 {
		return pendingSay{}, false
	}
	ps := b.pendingSays[0]
	b.pendingSays = b.pendingSays[1:]
	return ps, true
}

func (b *Bot) sendOfflineMeOrWhisper(s, target string) {
	b.mu.Lock()
	c := b.conn
	meNoOp := b.offlineMeNoOp
	b.mu.Unlock()
	if c == nil {
		return
	}
	if meNoOp && target != "" {
		b.whisper(target, s)
		return
	}
	reqUUID := uuid.New()
	b.mu.Lock()
	b.enqueuePendingSayLocked(pendingSay{id: reqUUID, text: s, target: target})
	b.mu.Unlock()
	err := c.WritePacket(&packet.CommandRequest{
		CommandLine: "/me | " + s,
		CommandOrigin: protocol.CommandOrigin{
			Origin:         protocol.CommandOriginPlayer,
			UUID:           reqUUID,
			PlayerUniqueID: 0,
		},
		Internal: false,
		Version:  "latest",
	})
	if err == nil {
		_ = c.Flush()
	}
}

// hasBotPrefix checks if a chat message starts with a recognized bot command prefix.
func hasBotPrefix(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	if strings.HasPrefix(low, "!b") {
		return true
	}
	for _, prefix := range []string{"bebot"} {
		if low == prefix || strings.HasPrefix(low, prefix+" ") || strings.HasPrefix(low, prefix+":") || strings.HasPrefix(low, prefix+",") {
			return true
		}
	}
	return false
}

// isBotTrigger returns true if the token is a bot prefix keyword.
func isBotTrigger(token string) bool {
	clean := strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(token, ":"), ","))
	switch clean {
	case "bebot", "!b", "!bebot":
		return true
	}
	return false
}

func (b *Bot) commandFromChat(sender, text string) {
	text = strings.TrimSpace(strings.Trim(text, "\ufeff\u200b\u200c\u200d"))
	if !hasBotPrefix(text) {
		return
	}
	if !b.isSuperuser(sender) && !isPublicCommand(text) {
		return
	}
	go func() {
		b.mu.Lock()
		b.fromConsole = false
		b.whisperTarget = ""
		b.commandSender = sender
		b.mu.Unlock()
		defer func() {
			b.mu.Lock()
			b.commandSender = ""
			b.mu.Unlock()
		}()
		b.command(text)
	}()
}

// parseArgs splits a command line string into arguments, supporting double and single quotes.
func parseArgs(s string) []string {
	var args []string
	var current strings.Builder
	inQuote := false
	quoteChar := rune(0)
	escaped := false
	hasContent := false

	for _, r := range s {
		if escaped {
			current.WriteRune(r)
			escaped = false
			hasContent = true
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		if inQuote {
			if r == quoteChar {
				inQuote = false
				quoteChar = 0
			} else {
				current.WriteRune(r)
			}
			hasContent = true
			continue
		}
		if r == '"' || r == '\'' {
			inQuote = true
			quoteChar = r
			hasContent = true
			continue
		}
		if unicode.IsSpace(r) {
			if hasContent {
				args = append(args, current.String())
				current.Reset()
				hasContent = false
			}
			continue
		}
		current.WriteRune(r)
		hasContent = true
	}
	if hasContent {
		args = append(args, current.String())
	}
	return args
}

func isPublicCommand(line string) bool {
	p := parseArgs(line)
	if len(p) == 0 {
		return false
	}
	clean0 := strings.TrimSuffix(strings.TrimSuffix(p[0], ":"), ",")
	if isBotTrigger(clean0) {
		p = p[1:]
	} else if strings.HasPrefix(strings.ToLower(clean0), "!b") && len(clean0) > 2 {
		p[0] = clean0[2:]
	}
	if len(p) == 0 {
		return false
	}
	switch strings.ToLower(p[0]) {
	case "nether", "day", "radar", "focus", "unfocus", "chunk", "inspect", "probe", "palette", "block", "trim", "gc", "memtrim", "memory":
		return true
	case "run-as", "runas", "as":
		if len(p) >= 3 {
			return isPublicCommand(strings.Join(p[2:], " "))
		}
		return true
	}
	return false
}

func (b *Bot) isSuperuser(name string) bool {
	return b.cfg.Superuser != "" && strings.EqualFold(cleanChatName(name), cleanChatName(b.cfg.Superuser))
}

func (b *Bot) consoleCommand(line string) {
	b.mu.Lock()
	b.fromConsole = true
	b.whisperTarget = ""
	b.commandSender = ""
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.fromConsole = false
		b.commandSender = ""
		b.mu.Unlock()
	}()
	b.command(line)
}

// ConsoleCommand runs a bot command as if typed at the local interactive console.
func (b *Bot) ConsoleCommand(line string) {
	b.consoleCommand(line)
}

func parseWhisper(msg string) (sender, text string, ok bool) {
	low := strings.ToLower(msg)
	marker := "whispers to you"
	pos := strings.Index(low, marker)
	if pos < 0 {
		return "", "", false
	}
	sender = cleanChatName(msg[:pos])
	rest := strings.TrimPrefix(strings.TrimSpace(msg[pos+len(marker):]), ":")
	return sender, strings.TrimSpace(rest), true
}

func (b *Bot) handleWhisper(sender, message string) {
	sender = cleanChatName(sender)
	message = strings.TrimSpace(strings.Trim(message, "\ufeff\u200b\u200c\u200d"))
	if message == "" {
		return
	}
	log.Printf("[whisper] <%s> %s\n", sender, message)
	if !b.isSuperuser(sender) || !hasBotPrefix(message) {
		return
	}
	b.mu.Lock()
	b.whisperTarget = sender
	b.commandSender = sender
	b.fromConsole = false
	b.mu.Unlock()
	go func() {
		defer func() {
			b.mu.Lock()
			b.whisperTarget = ""
			b.commandSender = ""
			b.mu.Unlock()
		}()
		b.command(message)
	}()
}

// handleChatPacket routes incoming Bedrock 1.26.70+ Managed Chat packets.
func (b *Bot) handleChatPacket(p *packet.Chat) {
	sender := p.SignedChat.AuthorName
	if strings.TrimSpace(sender) == "" {
		sender = p.SignedChat.SenderID
	}
	msg := p.SignedChat.ScanText
	if msg == "" {
		msg = p.SignedChat.RedactedText
	}
	if strings.TrimSpace(msg) == "" {
		return
	}
	if b.isOwnEcho(sender, msg) {
		return
	}
	log.Printf("[chat] <%s> %s\n", cleanChatName(sender), msg)
	b.commandFromChat(sender, msg)
}

func (b *Bot) isOwnEcho(sender, msg string) bool {
	if !config.DedupBotReplyOn(b.cfg) {
		return false
	}
	b.mu.Lock()
	c := b.conn
	name := b.botName
	b.mu.Unlock()
	if c != nil {
		if dn := c.IdentityData().DisplayName; dn != "" {
			name = dn
		}
	}
	if name == "" {
		name = "Bebot"
	}
	cleanSender := cleanChatName(sender)
	if cleanSender != "" && strings.EqualFold(cleanSender, name) {
		return true
	}
	trimmed := strings.TrimSpace(msg)
	if cleanSender == "" && strings.HasPrefix(strings.ToLower(trimmed), "* "+strings.ToLower(name)+" ") {
		return true
	}
	return false
}

// handleTextPacket routes incoming server Text packets (chat, whispers, translations, and raw lines).
func (b *Bot) handleTextPacket(p *packet.Text) {
	switch p.TextType {
	case packet.TextTypeChat:
		if from, msg, ok := parseWhisper(p.Message); ok {
			b.handleWhisper(from, msg)
			return
		}
		if b.isOwnEcho(p.SourceName, p.Message) {
			return
		}
		log.Printf("[chat] <%s> %s\n", cleanChatName(p.SourceName), p.Message)
		b.commandFromChat(p.SourceName, p.Message)
	case packet.TextTypeWhisper:
		if strings.TrimSpace(p.SourceName) == "" {
			if from, msg, ok := parseWhisper(p.Message); ok {
				b.handleWhisper(from, msg)
				return
			}
		}
		b.handleWhisper(p.SourceName, p.Message)
	case packet.TextTypeRaw, packet.TextTypeSystem, packet.TextTypeObject:
		if strings.Contains(p.Message, "commands.op.message") {
			b.mu.Lock()
			b.offlineSayNoOp = false
			b.offlineMeNoOp = false
			b.mu.Unlock()
			return
		}
		if strings.Contains(p.Message, "commands.deop.message") {
			b.mu.Lock()
			b.offlineSayNoOp = true
			b.mu.Unlock()
			return
		}
		if from, msg, ok := parseWhisper(p.Message); ok {
			b.handleWhisper(from, msg)
			return
		}
		if from, msg, ok := parseAngleBracketChat(p.Message); ok {
			log.Printf("[chat] <%s> %s\n", from, msg)
			b.commandFromChat(from, msg)
		}
	case packet.TextTypeTranslation, packet.TextTypeTip, packet.TextTypePopup:
		if strings.Contains(p.Message, "commands.message.display.incoming") && len(p.Parameters) >= 2 {
			b.handleWhisper(p.Parameters[0], p.Parameters[1])
			return
		}
		if (strings.Contains(p.Message, "chat.type.text") || strings.Contains(p.Message, "chat.type.announcement")) && len(p.Parameters) >= 2 {
			log.Printf("[chat] <%s> %s\n", cleanChatName(p.Parameters[0]), p.Parameters[1])
			b.commandFromChat(p.Parameters[0], p.Parameters[1])
			return
		}
		if strings.Contains(p.Message, "tile.bed") {
			log.Printf("bebot: bed message: %s params=%v\n", p.Message, p.Parameters)
			if bedMsg := formatBedTranslation(p.Message); bedMsg != "" {
				b.reply(bedMsg)
			}
		}
	}
}

func parseAngleBracketChat(msg string) (sender, text string, ok bool) {
	trimmed := strings.TrimSpace(msg)
	if !strings.HasPrefix(trimmed, "<") {
		return "", "", false
	}
	end := strings.Index(trimmed, ">")
	if end <= 1 {
		return "", "", false
	}
	sender = cleanChatName(trimmed[1:end])
	if sender == "" {
		return "", "", false
	}
	return sender, strings.TrimSpace(trimmed[end+1:]), true
}

func (b *Bot) runCommand(cmd string) {
	b.runCommandInternal(cmd, false)
}

func (b *Bot) runCommandInternal(cmd string, quiet bool) {
	b.mu.Lock()
	c := b.conn
	viaChat := b.cfg.CommandsViaChat != nil && *b.cfg.CommandsViaChat
	b.mu.Unlock()
	if c == nil {
		log.Println("bebot: not connected; cannot run command")
		return
	}
	if !strings.HasPrefix(cmd, "/") {
		cmd = "/" + cmd
	}
	var err error
	if viaChat {
		err = c.WritePacket(&packet.Text{TextType: packet.TextTypeChat, Message: cmd, NeedsTranslation: false})
	} else {
		err = c.WritePacket(&packet.CommandRequest{
			CommandLine: cmd,
			CommandOrigin: protocol.CommandOrigin{
				Origin:         protocol.CommandOriginPlayer,
				UUID:           uuid.New(),
				PlayerUniqueID: 0,
			},
			Internal: false,
			Version:  "latest",
		})
	}
	if err != nil {
		log.Println("bebot: command failed:", ExplainError(err))
		return
	}
	if err := c.Flush(); err != nil {
		log.Println("bebot: command flush failed:", ExplainError(err))
		return
	}
	if !quiet {
		log.Println("bebot: executed command:", cmd)
	}
}

// RunCommand executes a Minecraft slash command on the server connection.
func (b *Bot) RunCommand(cmd string) {
	b.runCommand(cmd)
}

func (b *Bot) whisper(target, message string) {
	b.mu.Lock()
	c := b.conn
	viaChat := b.cfg.CommandsViaChat != nil && *b.cfg.CommandsViaChat
	b.mu.Unlock()
	if c == nil {
		return
	}
	cmd := "/w " + target + " " + message
	var err error
	if viaChat {
		err = c.WritePacket(&packet.Text{TextType: packet.TextTypeChat, Message: cmd, NeedsTranslation: false})
	} else {
		err = c.WritePacket(&packet.CommandRequest{
			CommandLine: cmd,
			CommandOrigin: protocol.CommandOrigin{
				Origin:         protocol.CommandOriginPlayer,
				UUID:           uuid.New(),
				PlayerUniqueID: 0,
			},
			Internal: false,
			Version:  "latest",
		})
	}
	if err != nil {
		log.Println("bebot: whisper failed:", ExplainError(err))
		return
	}
	_ = c.Flush()
}

func cleanChatName(name string) string {
	if !strings.ContainsRune(name, '§') {
		return strings.TrimSpace(name)
	}
	runes := []rune(name)
	out := make([]rune, 0, len(runes))
	for i := 0; i < len(runes); i++ {
		if runes[i] == '\u00a7' && i+1 < len(runes) {
			i++
			continue
		}
		out = append(out, runes[i])
	}
	return strings.TrimSpace(string(out))
}

// resolvePlayer searches for an online player by name (case-insensitive, ignoring color codes).
func (b *Bot) resolvePlayer(name string) (player, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	clean := cleanChatName(name)
	target := strings.ToLower(clean)
	if target == "" {
		return player{}, false
	}

	// 1. Direct lowercase lookup
	if p, ok := b.players[target]; ok && p.online {
		return p, true
	}

	// 2. Iterate map comparing cleaned names
	for k, p := range b.players {
		if !p.online {
			continue
		}
		if strings.EqualFold(k, target) ||
			strings.EqualFold(cleanChatName(p.name), clean) ||
			strings.EqualFold(p.name, name) {
			return p, true
		}
	}
	return player{}, false
}

// followCmd handles the 'follow' command.
// Syntax: follow [playername] or follow stop
// If no name is provided, the command sender is followed.
func (b *Bot) followCmd(args []string) {
	if len(args) >= 1 {
		arg0 := strings.ToLower(args[0])
		if arg0 == "stop" || arg0 == "clear" || arg0 == "off" {
			b.mode = modeIdle
			b.followTarget = ""
			b.mimicTarget = ""
			b.followOffsetX = 0
			b.followOffsetZ = 0
			b.reply("Stopped following.")
			return
		}
	}

	targetName := ""
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		b.mu.Lock()
		targetName = b.commandSender
		b.mu.Unlock()
		targetName = cleanChatName(strings.TrimSpace(targetName))
		if targetName == "" {
			b.reply("Usage: follow <playername> (or use in-game to follow yourself)")
			return
		}
	} else {
		targetName = cleanChatName(strings.TrimSpace(args[0]))
	}

	// Cannot follow self
	if b.matchesIdentifier(targetName) || strings.EqualFold(cleanChatName(b.botName), targetName) {
		b.reply("Cannot follow myself!")
		return
	}

	// Verify player exists on server
	pEntry, found := b.resolvePlayer(targetName)
	if !found {
		b.reply(fmt.Sprintf("Player '%s' not found or offline.", targetName))
		return
	}

	displayName := pEntry.name
	if displayName == "" {
		displayName = targetName
	}
	var offX, offZ float32
	if len(args) >= 2 {
		switch strings.ToLower(args[1]) {
		case "left":
			dist := float32(2)
			if len(args) >= 3 {
				if d, err := strconv.ParseFloat(args[2], 32); err == nil {
					dist = float32(d)
				}
			}
			offX = -dist
		case "right":
			dist := float32(2)
			if len(args) >= 3 {
				if d, err := strconv.ParseFloat(args[2], 32); err == nil {
					dist = float32(d)
				}
			}
			offX = dist
		case "front":
			dist := float32(2)
			if len(args) >= 3 {
				if d, err := strconv.ParseFloat(args[2], 32); err == nil {
					dist = float32(d)
				}
			}
			offZ = dist
		case "back":
			dist := float32(2)
			if len(args) >= 3 {
				if d, err := strconv.ParseFloat(args[2], 32); err == nil {
					dist = float32(d)
				}
			}
			offZ = -dist
		default:
			if len(args) >= 3 {
				if dx, err1 := strconv.ParseFloat(args[1], 32); err1 == nil {
					if dz, err2 := strconv.ParseFloat(args[2], 32); err2 == nil {
						offX = float32(dx)
						offZ = float32(dz)
					}
				}
			}
		}
	}
	b.followOffsetX = offX
	b.followOffsetZ = offZ
	b.followTarget = displayName
	b.mimicTarget = displayName
	b.mode = modeFollowing
	if offX != 0 || offZ != 0 {
		b.reply(fmt.Sprintf("Following %s (offset %.1f, %.1f)…", displayName, offX, offZ))
	} else {
		b.reply("Following " + displayName + "…")
	}
}

func (b *Bot) reply(message string) {
	b.mu.Lock()
	hook := b.testReplyHook
	b.mu.Unlock()
	if hook != nil {
		hook(message)
	}

	rawLines := strings.Split(message, "\n")
	var lines []string
	for _, rawLine := range rawLines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		lines = append(lines, splitReplyLine(line, 240)...)
	}
	for i, line := range lines {
		if b.botLogger != nil {
			b.botLogger.Println(line)
		} else {
			log.Println("bebot:", line)
		}

		b.mu.Lock()
		target := b.whisperTarget
		fromConsole := b.fromConsole
		b.mu.Unlock()

		if target != "" {
			b.whisper(target, line)
		} else if !fromConsole {
			b.say(line)
		}

		if (target != "" || !fromConsole) && len(lines) > 1 && i < len(lines)-1 {
			time.Sleep(15 * time.Millisecond)
		}
	}
}

func splitReplyLine(line string, maxBytes int) []string {
	if len(line) <= maxBytes || maxBytes <= 0 {
		return []string{line}
	}
	var out []string
	for len(line) > maxBytes {
		cut := -1
		for _, sep := range []string{" | ", ", ", " "} {
			if idx := strings.LastIndex(line[:maxBytes+1], sep); idx > 0 {
				cut = idx + len(sep)
				if sep == " | " {
					cut = idx
				}
				break
			}
		}
		if cut <= 0 {
			cut = maxBytes
		}
		chunk := strings.TrimSpace(strings.TrimPrefix(line[:cut], "|"))
		if chunk != "" {
			out = append(out, chunk)
		}
		line = strings.TrimSpace(strings.TrimPrefix(line[cut:], "|"))
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

func formatBedTranslation(msg string) string {
	switch {
	case strings.Contains(msg, "notSafe"):
		return "You may not rest now; there are monsters nearby."
	case strings.Contains(msg, "notValid"):
		return "Your home bed was missing or obstructed."
	case strings.Contains(msg, "occupied"):
		return "This bed is occupied."
	case strings.Contains(msg, "noSleep"):
		return "You can sleep only at night and during thunderstorms."
	case strings.Contains(msg, "tooFar"):
		return "The bed is too far away."
	case strings.Contains(msg, "respawnSet"):
		return "Respawn point set."
	case strings.Contains(msg, "obstructed"):
		return "This bed is obstructed."
	default:
		return ""
	}
}

func (b *Bot) command(line string) {
	b.commandInternal(line, false)
}

func (b *Bot) commandInternal(line string, bypassFocus bool) {
	line = strings.Trim(line, "\ufeff\u200b\u200c\u200d \t\r\n")
	p := parseArgs(line)
	if len(p) == 0 {
		return
	}
	clean0 := strings.TrimSuffix(strings.TrimSuffix(p[0], ":"), ",")
	if isBotTrigger(clean0) {
		p = p[1:]
	} else if strings.HasPrefix(strings.ToLower(clean0), "!b") && len(clean0) > 2 {
		p[0] = clean0[2:]
	}
	if len(p) == 0 {
		return
	}
	cmdName := strings.ToLower(p[0])
	if !bypassFocus && b.shouldIgnoreCommandDueToFocus(cmdName) {
		return
	}
	if commands.DefaultRegistry.Dispatch(b, cmdName, p[1:]) {
		return
	}
	b.dispatchBotCommand(cmdName, p)
}
