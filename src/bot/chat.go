package bot

import (
	"fmt"
	"log"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"bebot/src/commands"
	"bebot/src/config"

	"github.com/go-gl/mathgl/mgl32"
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
		log.Println("bebot:", line)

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
	switch cmdName {
	case "focus":
		b.focusCmd(p[1:])
	case "unfocus":
		b.unfocusCmd()
	case "run-as", "runas", "as":
		b.runAsCmd(p[1:])
	case "all":
		if len(p) < 2 {
			b.reply("Usage: all <command...>")
			return
		}
		b.commandInternal(strings.Join(p[1:], " "), true)
	case "find", "scan", "locate":
		b.findCmd(p[1:])
	case "trigger", "triggers", "on":
		b.triggerCmd(p[1:])
	case "say":
		if len(p) < 2 {
			b.reply("Usage: say <message>")
			return
		}
		b.say(strings.Join(p[1:], " "))
	case "cmd", "slash":
		if len(p) < 2 {
			b.reply("Usage: cmd <minecraft command>")
			return
		}
		b.runCommand(strings.Join(p[1:], " "))
	case "config", "cfg":
		b.configCmd(p[1:])
	case "rule", "rules":
		b.ruleCmd(p[1:])
	case "respawn":
		b.manualRespawnCmd()
	case "stopkill":
		b.mu.Lock()
		b.killTarget = ""
		b.mu.Unlock()
		b.reply("Stopped killing.")
	case "kill":
		if len(p) < 3 {
			b.reply("Usage: kill <target> <cps>")
			return
		}
		targetName := strings.ToLower(p[1])
		cps, err := strconv.Atoi(p[2])
		if err != nil || cps <= 0 || cps > 100 {
			b.reply("Invalid CPS (must be 1-100).")
			return
		}
		b.mu.Lock()
		pEntry, ok := b.players[targetName]
		if !ok || !pEntry.online || pEntry.id == 0 {
			b.mu.Unlock()
			b.reply("Cannot find target nearby.")
			return
		}
		b.killTarget = targetName
		b.mu.Unlock()
		b.reply(fmt.Sprintf("Killing %s at %d CPS...", pEntry.name, cps))
		go b.killLoop(targetName, cps)
	case "payback":
		b.mu.Lock()
		b.payback = !b.payback
		if len(p) > 1 {
			b.payback = strings.EqualFold(p[1], "on") || strings.EqualFold(p[1], "true")
		}
		state := "off"
		if b.payback {
			state = "on"
		}
		b.mu.Unlock()
		b.reply("Payback mode is now " + state + ".")
	case "autofish":
		b.mu.Lock()
		b.autoFish = !b.autoFish
		if len(p) > 1 {
			b.autoFish = strings.EqualFold(p[1], "on") || strings.EqualFold(p[1], "true")
		}
		if !b.autoFish {
			b.fishingHookID = 0
		}
		state := "off"
		if b.autoFish {
			state = "on"
		}
		b.mu.Unlock()
		b.reply("Auto-fish is now " + state + ".")
		if state == "on" {
			if b.selectFishingRod() {
				b.useItemInHand()
			} else {
				b.reply("Auto-fish: no fishing_rod found in inventory.")
			}
		}
	case "eat":
		b.eatCmd(p[1:])
	case "stopeat":
		b.stopEatCmd()
	case "follow":
		b.followCmd(p[1:])
	case "mimic":
		if len(p) < 2 || strings.EqualFold(p[1], "clear") || strings.EqualFold(p[1], "stop") {
			b.mode = modeIdle
			b.followTarget = ""
			b.mimicTarget = ""
			b.reply("Cleared mimic mode.")
			return
		}
		b.mimicTarget = p[1]
		b.followTarget = p[1]
		b.mode = modeMimic
		b.reply("Mimicking " + p[1] + "!")
	case "camic":
		if len(p) < 2 || strings.EqualFold(p[1], "clear") || strings.EqualFold(p[1], "stop") {
			b.mode = modeIdle
			b.followTarget = ""
			b.mimicTarget = ""
			b.reply("Cleared camera mimic mode.")
			return
		}
		b.mimicTarget = p[1]
		b.followTarget = p[1]
		b.mode = modeCamic
		b.reply("Following camera rotation of " + p[1] + "!")
	case "lookat":
		if len(p) != 1 && len(p) != 2 && len(p) != 4 {
			b.reply("Usage: lookat [player] or lookat <x> <y> <z>")
			return
		}
		b.followTarget = ""
		b.mimicTarget = ""
		b.lookAtTarget = ""
		b.lookAtPos = nil
		if len(p) == 2 {
			b.lookAtTarget = p[1]
		} else if len(p) == 4 {
			var x, y, z float32
			if _, err := fmt.Sscanf(strings.Join(p[1:4], " "), "%f %f %f", &x, &y, &z); err != nil {
				b.reply("Usage: lookat [player] or lookat <x> <y> <z>")
				return
			}
			position := mgl32.Vec3{x, y, z}
			b.lookAtPos = &position
		}
		b.mode = modeLookAt
		if b.lookAtPos != nil {
			b.reply(fmt.Sprintf("Looking at (%.1f, %.1f, %.1f).", b.lookAtPos.X(), b.lookAtPos.Y(), b.lookAtPos.Z()))
		} else if b.lookAtTarget == "" {
			b.reply("Looking at the nearest player.")
		} else {
			b.reply("Looking at " + b.lookAtTarget + ".")
		}
	case "stoplookat":
		b.mode = modeIdle
		b.lookAtTarget = ""
		b.lookAtPos = nil
		b.reply("Stopped looking.")
	case "sneak":
		if len(p) > 2 {
			b.reply("Usage: sneak [on|off|toggle]")
			return
		}
		switch {
		case len(p) == 1, strings.EqualFold(p[1], "toggle"):
			b.sneaking = !b.sneaking
		case strings.EqualFold(p[1], "on"), strings.EqualFold(p[1], "true"):
			b.sneaking = true
		case strings.EqualFold(p[1], "off"), strings.EqualFold(p[1], "false"):
			b.sneaking = false
		default:
			b.reply("Usage: sneak [on|off|toggle]")
			return
		}
		b.reply(fmt.Sprintf("Sneaking %v.", b.sneaking))
	case "unsneak":
		b.sneaking = false
		b.reply("Sneaking disabled.")
	case "jump":
		if len(p) > 1 && (strings.EqualFold(p[1], "off") || strings.EqualFold(p[1], "stop") || strings.EqualFold(p[1], "0") || strings.EqualFold(p[1], "false") || strings.EqualFold(p[1], "clear")) {
			b.mu.Lock()
			b.jumpIntervalTicks = 0
			b.jumpTicks = 0
			b.mu.Unlock()
			b.reply("Periodic jumping disabled.")
			return
		}
		freqSec := 10.0
		if len(p) > 1 {
			val, err := strconv.ParseFloat(p[1], 64)
			if err != nil || val <= 0 {
				b.reply("Usage: jump [freq_seconds, default: 10] | jump stop")
				return
			}
			freqSec = val
		}
		ticks := int(freqSec * 20)
		if ticks < 10 {
			ticks = 10
			freqSec = 0.5
		}
		b.mu.Lock()
		b.jumpIntervalTicks = ticks
		b.jumpTicks = ticks
		b.mu.Unlock()
		b.reply(fmt.Sprintf("Periodic jumping enabled (jumping every %.1fs).", freqSec))
	case "stopjump":
		b.mu.Lock()
		b.jumpIntervalTicks = 0
		b.jumpTicks = 0
		b.mu.Unlock()
		b.reply("Periodic jumping disabled.")
	case "headshake", "shake":
		if len(p) >= 2 && strings.EqualFold(p[1], "clear") {
			b.headshake = headshakeNone
			b.headshakeTicks = 0
			b.reply("Headshake cleared.")
			return
		}
		if len(p) < 2 || len(p) > 3 {
			b.reply("Usage: headshake yes|no [repeat:true|false] | headshake clear")
			return
		}
		var mode headshakeMode
		switch strings.ToLower(p[1]) {
		case "yes", "y", "nod":
			mode = headshakeYes
		case "no", "n":
			mode = headshakeNo
		default:
			b.reply("Usage: headshake yes|no [repeat:true|false] | headshake clear")
			return
		}
		repeat := false
		if len(p) == 3 {
			repeat = strings.EqualFold(p[2], "true") || strings.EqualFold(p[2], "yes") || p[2] == "1"
		}
		b.headshake = mode
		b.headshakeRepeat = repeat
		b.headshakeTicks = 0
		b.reply(fmt.Sprintf("Headshaking %s (repeat=%v).", p[1], repeat))
	case "emote":
		b.emoteCmd(p[1:])
	case "skin":
		b.skinCmd(p[1:])
	case "nether":
		b.netherCmd(p[1:])
	case "renderdistance":
		if len(p) < 2 {
			b.reply("Usage: renderdistance <chunks>")
			return
		}
		dist, err := strconv.Atoi(p[1])
		if err != nil || dist < 1 {
			b.reply("Invalid render distance.")
			return
		}
		b.mu.Lock()
		b.cfg.Behaviour.RenderDistance = int32(dist)
		c := b.conn
		b.mu.Unlock()
		if c != nil {
			_ = c.WritePacket(&packet.RequestChunkRadius{ChunkRadius: int32(dist), MaxChunkRadius: uint8(dist)})
			b.reply(fmt.Sprintf("Requested chunk radius update to %d", dist))
		}
	case "sleep":
		b.handleSleepCmd(p)
	case "wake", "wakeup", "unsleep":
		b.wakeUp()
	case "place", "placeblock":
		b.placeCmd(p)
	case "cage":
		b.cageCmd(p[1:])
	case "note", "noteblock":
		b.noteCmd(p[1:])
	case "notefloor":
		b.noteFloorCmd(p[1:])
	case "chunk":
		b.chunkCmd(p[1:])
	case "palette":
		b.paletteCmd(p[1:])
	case "block":
		b.blockCmd(p[1:])
	case "trim", "gc", "memtrim":
		b.execTrimMemory()
	case "inspect", "probe":
		b.inspectCmd(p[1:])
	case "break", "breakat", "breakcoord", "mine", "mineat", "minearea", "minespace", "breakarea", "breakspace", "mineloop", "minefarm", "minetimeout":
		if len(p) >= 2 && strings.EqualFold(p[1], "air") {
			if len(p) >= 3 && (strings.EqualFold(p[2], "clear") || strings.EqualFold(p[2], "reset")) {
				b.mu.Lock()
				b.mineAirRuntimeIDs = computeDefaultAirRuntimeIDs(b.serverUseHashes)
				b.mu.Unlock()
				b.reply(fmt.Sprintf("Reset air block runtime IDs to defaults (useNetworkHashes=%v).", b.serverUseHashes))
				return
			}
			if len(p) >= 3 && (strings.EqualFold(p[2], "remove") || strings.EqualFold(p[2], "rm") || strings.EqualFold(p[2], "del") || strings.EqualFold(p[2], "delete")) {
				if len(p) >= 4 {
					if id, err := strconv.ParseUint(p[3], 10, 32); err == nil {
						b.mu.Lock()
						if b.mineAirRuntimeIDs != nil {
							delete(b.mineAirRuntimeIDs, uint32(id))
						}
						b.mu.Unlock()
						b.reply(fmt.Sprintf("Removed %d from known air runtime IDs.", id))
						return
					}
				}
				b.reply("Usage: mine air remove <runtimeID>")
				return
			}
			if len(p) >= 3 && (strings.EqualFold(p[2], "add") || strings.EqualFold(p[2], "set")) {
				if len(p) >= 4 {
					if id, err := strconv.ParseUint(p[3], 10, 32); err == nil {
						b.mu.Lock()
						if b.mineAirRuntimeIDs == nil {
							b.mineAirRuntimeIDs = make(map[uint32]bool)
						}
						b.mineAirRuntimeIDs[uint32(id)] = true
						b.mu.Unlock()
						b.reply(fmt.Sprintf("Added %d to known air runtime IDs.", id))
						return
					}
				}
				b.reply("Usage: mine air add <runtimeID>")
				return
			}
			if len(p) >= 5 {
				var x, y, z int32
				if _, err := fmt.Sscanf(strings.Join(p[2:5], " "), "%d %d %d", &x, &y, &z); err == nil {
					target := protocol.BlockPos{x, y, z}
					b.mu.Lock()
					rid, known := b.blockRuntimeIDs[target]
					isAir := b.mineAirRuntimeIDs != nil && b.mineAirRuntimeIDs[rid]
					b.mu.Unlock()
					if known {
						statusStr := "solid"
						if isAir || rid == 0 {
							statusStr = "air"
						}
						b.reply(fmt.Sprintf("Block at (%d, %d, %d) has cached runtime ID %d (%s).",
							x, y, z, rid, statusStr))
					} else {
						b.reply(fmt.Sprintf("Block at (%d, %d, %d) has no cached runtime ID.",
							x, y, z))
					}
					return
				}
			}
			b.mu.Lock()
			var ids []uint32
			for id := range b.mineAirRuntimeIDs {
				ids = append(ids, id)
			}
			b.mu.Unlock()
			sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
			b.reply(fmt.Sprintf("Known air runtime IDs: %v", ids))
			return
		}
		if strings.EqualFold(p[0], "minetimeout") || (len(p) >= 2 && strings.EqualFold(p[1], "timeout")) {
			argIdx := 2
			if strings.EqualFold(p[0], "minetimeout") {
				argIdx = 1
			}
			if len(p) <= argIdx {
				b.mu.Lock()
				to := b.mineTimeoutSec
				if to <= 0 {
					to = 3.0
				}
				b.mu.Unlock()
				b.reply(fmt.Sprintf("Current mine timeout: %.1fs. Usage: mine timeout <seconds>", to))
				return
			}
			sec, err := strconv.ParseFloat(p[argIdx], 64)
			if err != nil || sec <= 0 {
				b.reply("Usage: mine timeout <seconds> (e.g. mine timeout 3.0)")
				return
			}
			b.mu.Lock()
			b.mineTimeoutSec = sec
			b.cfg.Behaviour.Mining.TimeoutSec = sec
			b.mu.Unlock()
			b.reply(fmt.Sprintf("Mine timeout set to %.1fs", sec))
			return
		}
		repeat := strings.EqualFold(p[0], "mineloop") || strings.EqualFold(p[0], "minefarm")
		if len(p) >= 7 && len(p) <= 11 {
			var ax, ay, az, bx, by, bz int32
			if _, err := fmt.Sscanf(strings.Join(p[1:7], " "), "%d %d %d %d %d %d", &ax, &ay, &az, &bx, &by, &bz); err != nil {
				b.reply("Usage: mine <ax> <ay> <az> <bx> <by> <bz> [repeat: true|false] [faceAccurate: true|false]")
				return
			}
			ticks := 0
			faceAccurate := false
			boolIdx := 0
			for _, rawArg := range p[7:] {
				arg := strings.ToLower(rawArg)
				if arg == "repeat" || arg == "loop" || arg == "repeat:true" || arg == "repeat=true" {
					repeat = true
				} else if arg == "repeat:false" || arg == "repeat=false" || arg == "norepeat" || arg == "once" {
					repeat = false
				} else if arg == "face" || arg == "faceaccurate" || arg == "accurate" || arg == "face:true" || arg == "face=true" {
					faceAccurate = true
				} else if arg == "face:false" || arg == "face=false" {
					faceAccurate = false
				} else if bVal, err := strconv.ParseBool(arg); err == nil {
					if boolIdx == 0 && !strings.EqualFold(p[0], "mineloop") && !strings.EqualFold(p[0], "minefarm") {
						repeat = bVal
						boolIdx++
					} else {
						faceAccurate = bVal
						boolIdx++
					}
				} else if t, err := strconv.Atoi(arg); err == nil && t >= 0 {
					ticks = t
				}
			}
			b.startMiningArea(ax, ay, az, bx, by, bz, ticks, repeat, faceAccurate)
			return
		}
		if len(p) < 5 || len(p) > 6 {
			b.reply("Usage: break <x> <y> <z> <animation: true|false> [repeat: true|false] OR mine <ax> <ay> <az> <bx> <by> <bz> [repeat: true|false] [faceAccurate: true|false]")
			return
		}
		var x, y, z int32
		if _, err := fmt.Sscanf(strings.Join(p[1:4], " "), "%d %d %d", &x, &y, &z); err != nil {
			b.reply("Usage: break <x> <y> <z> <animation: true|false> [repeat: true|false]")
			return
		}
		animate, err := strconv.ParseBool(p[4])
		if err != nil {
			b.reply("Usage: break <x> <y> <z> <animation: true|false> [repeat: true|false]")
			return
		}
		repeat = false
		if len(p) == 6 {
			repeat, err = strconv.ParseBool(p[5])
			if err != nil {
				b.reply("Usage: break <x> <y> <z> <animation: true|false> [repeat: true|false]")
				return
			}
		}
		b.startBreaking(protocol.BlockPos{x, y, z}, animate, repeat)
	case "stopbreak", "cancelbreak", "abortbreak", "stopmine", "cancelmine":
		b.stopMiningArea()
		b.stopBreaking()
	case "droploop", "loopdrop":
		b.dropLoopCmd(p)
	case "stopdroploop", "stoploopdrop", "stopdrop":
		if b.stopDropLoop() {
			b.reply("Drop loop stopped.")
		} else {
			b.reply("Drop loop was not running.")
		}
	case "dropall":
		method := b.dropMethodFromConfig()
		random := false
		each := false
		for _, arg := range p[1:] {
			argLower := strings.ToLower(arg)
			if bVal, err := strconv.ParseBool(argLower); err == nil {
				random = bVal
			} else if argLower == "random" {
				random = true
			} else if argLower == "each" || argLower == "seq" || argLower == "sequence" || argLower == "sequential" || argLower == "1by1" {
				each = true
			} else if argLower == "all" || argLower == "batch" || argLower == "instant" {
				each = false
			}
		}
		b.dropSlots(0, len(b.inventory), 0, method, random, each)
		b.dropEquipSlots(method, random)
	case "inv", "inventory", "myinv", "items":
		if len(p) >= 2 && (strings.EqualFold(p[1], "sort") || strings.EqualFold(p[1], "compact")) {
			b.sortInventoryCmd(p)
			return
		}
		b.inventoryCmd(p)
	case "sort-inv", "sortinv", "sort", "sort-inventory":
		b.sortInventoryCmd(p)
	case "transfer":
		b.transferCmd(p)
	case "loot", "steal":
		b.lootCmd(p)
	case "take":
		b.takeCmd(p)
	case "container", "chest", "viewchest", "viewcontainer":
		b.viewContainerCmd(p)
	case "open", "opencontainer":
		b.openContainerCmd(p)
	case "close", "closecontainer":
		b.closeContainerCmd(p)
	case "bundletest":
		b.bundleTestCmd(p)
	case "drop":
		method := b.dropMethodFromConfig()
		if len(p) < 2 || len(p) > 4 {
			b.reply("Usage: drop <slot> [amount] [random: true|false]")
			return
		}
		slot, err := strconv.Atoi(p[1])
		if err != nil || slot < 0 || slot >= len(b.inventory) {
			b.reply("Usage: drop <slot> [amount] [random: true|false]")
			return
		}
		amount := 0
		random := false
		for _, arg := range p[2:] {
			if a, err := strconv.Atoi(arg); err == nil && a > 0 {
				amount = a
			} else if bVal, err := strconv.ParseBool(arg); err == nil {
				random = bVal
			} else if strings.EqualFold(arg, "random") {
				random = true
			}
		}
		b.dropSlots(slot, 1, amount, method, random, false)
	case "help", "commands", "commandlist":
		b.helpCmd(p)
	case "hotbar", "slot":
		if len(p) != 2 {
			b.reply("Usage: hotbar <0-9>")
			return
		}
		slot, err := strconv.Atoi(p[1])
		if err != nil || slot < 0 || slot > 9 {
			b.reply("Usage: hotbar <0-9>")
			return
		}
		b.selectHotbar(byte(slot))
	case "count":
		if len(p) < 2 {
			b.reply("Usage: count <beds|villagers|golems>")
			return
		}
		arg := strings.ToLower(p[1])
		switch arg {
		case "beds":
			log.Println("bebot: count beds is limited to decoded chunks; gophertunnel is receiving chunk packets")
		case "villagers", "villager":
			b.mu.Lock()
			count := 0
			for _, entityType := range b.entities {
				if entityType == "minecraft:villager" || entityType == "minecraft:villager_v2" {
					count++
				}
			}
			b.mu.Unlock()
			b.reply(fmt.Sprintf("There are %d villagers nearby.", count))
		case "golems", "golem", "irongolem", "irongolems":
			b.mu.Lock()
			count := 0
			for _, entityType := range b.entities {
				if entityType == "minecraft:iron_golem" {
					count++
				}
			}
			b.mu.Unlock()
			b.reply(fmt.Sprintf("There are %d iron golems nearby.", count))
		default:
			b.reply("Usage: count <beds|villagers|golems>")
		}
	case "online", "players", "list":
		b.online()
	case "nearby", "near":
		b.nearby()
	case "radar":
		b.radarCmd()
	case "coords", "coord", "coordinates", "playercoords", "playerpos", "pos", "positions", "where":
		b.coords()
	case "status", "stat", "info":
		b.statusCmd()
	case "mem", "memory":
		b.memCmd(p[1:])
	case "idle", "stop":
		b.stopPath()
		b.stopMiningArea()
		b.stopBreaking()
		b.mode = modeIdle
		b.followTarget = ""
		b.mimicTarget = ""
		b.lookAtTarget = ""
		b.lookAtPos = nil
		b.velocityY = 0
		b.spinActive = false
		b.eating = false
		b.eatTicks = 0
		b.mu.Lock()
		b.stopPatrolLocked()
		b.jumpIntervalTicks = 0
		b.jumpTicks = 0
		b.mu.Unlock()
		if len(p) > 1 && strings.EqualFold(p[1], "reset") {
			b.idleYaw = 0
			b.idlePitch = 0
			b.reply("bebot: idle (reset).")
		} else {
			b.idleYaw = b.facingYaw
			b.idlePitch = b.facingPitch
			b.reply("bebot: idle.")
		}
	case "waypoint", "waypoints", "wp":
		b.waypointCmd(p[1:])
	case "goto", "pathfind":
		b.gotoCmd(p[1:])
	case "patrol":
		b.patrolCmd(p[1:])
	case "stash":
		b.stashCmd(p[1:])
	case "stoppath", "cancelpath":
		b.mu.Lock()
		b.stopPatrolLocked()
		b.mu.Unlock()
		b.stopPathCmd()
	case "map", "feetmap":
		b.mu.Lock()
		botPos := b.pos
		target := b.pathTargetPos
		b.mu.Unlock()
		wv := NewBotWorldView(b)
		feetPos := vec3ToBlockPos(botPos)
		if len(p) > 1 {
			if customY, err := strconv.ParseInt(p[1], 10, 32); err == nil {
				feetPos = protocol.BlockPos{feetPos.X(), int32(customY), feetPos.Z()}
			}
		}
		feetMap := formatFeetDebugMap(wv, feetPos, target)
		b.reply(feetMap)
	case "move":
		if len(p) < 4 {
			b.reply("Usage: move <x> <y> <z>")
			return
		}
		var tx, ty, tz float32
		if _, err := fmt.Sscanf(strings.Join(p[1:4], " "), "%f %f %f", &tx, &ty, &tz); err != nil {
			b.reply("Usage: move <x> <y> <z>")
			return
		}
		b.mu.Lock()
		b.moveTarget = mgl32.Vec3{tx, ty, tz}
		b.mode = modeMoving
		b.followTarget = ""
		b.mimicTarget = ""
		b.lookAtTarget = ""
		b.lookAtPos = nil
		b.mu.Unlock()
		b.reply(fmt.Sprintf("Moving to (%.1f, %.1f, %.1f)…", tx, ty, tz))
	case "spin":
		b.spinCmd(p[1:])
	case "rejoin", "reconnect":
		b.reply("Reconnecting...")
		go b.Reconnect()
	case "quit", "exit":
		b.reply("Disconnecting. Bye!")
		b.quitting = true
		b.Close()
	default:
		b.reply("Unknown command: " + p[0])
	}
}

func (b *Bot) netherCmd(args []string) {
	var x, y, z float32
	switch len(args) {
	case 2:
		if _, err := fmt.Sscanf(strings.Join(args[0:2], " "), "%f %f", &x, &z); err != nil {
			b.reply("Usage: nether <x z> or nether <x y z>")
			return
		}
		b.reply(fmt.Sprintf("Nether: (%.1f, %.1f)", x/8, z/8))
	case 3:
		if _, err := fmt.Sscanf(strings.Join(args[0:3], " "), "%f %f %f", &x, &y, &z); err != nil {
			b.reply("Usage: nether <x z> or nether <x y z>")
			return
		}
		b.reply(fmt.Sprintf("Nether: (%.1f, %.1f, %.1f)", x/8, y, z/8))
	default:
		b.reply("Usage: nether <x z> or nether <x y z>")
	}
}

func (b *Bot) handleSleepCmd(p []string) {
	if len(p) >= 2 && (strings.EqualFold(p[1], "wake") || strings.EqualFold(p[1], "stop") || strings.EqualFold(p[1], "up") || strings.EqualFold(p[1], "leave")) {
		b.wakeUp()
		return
	}
	if len(p) >= 4 {
		var x, y, z int32
		if _, err := fmt.Sscanf(strings.Join(p[1:4], " "), "%d %d %d", &x, &y, &z); err == nil {
			go b.interactBed(protocol.BlockPos{x, y, z})
			return
		}
	}
	// Fallback to the block directly in front of the bot
	b.mu.Lock()
	yaw := b.facingYaw
	botPos := b.pos
	b.mu.Unlock()
	rad := float64(yaw) * math.Pi / 180
	frontX := int32(math.Floor(float64(botPos.X() - float32(math.Sin(rad))*1.2)))
	frontY := int32(math.Floor(float64(botPos.Y())))
	frontZ := int32(math.Floor(float64(botPos.Z() + float32(math.Cos(rad))*1.2)))
	go b.interactBed(protocol.BlockPos{frontX, frontY, frontZ})
}
