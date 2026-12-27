package bot

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

var noteNamesByPitch = [25]string{
	"F#3", "G3", "G#3", "A3", "A#3", "B3",
	"C4", "C#4", "D4", "D#4", "E4", "F4",
	"F#4", "G4", "G#4", "A4", "A#4", "B4",
	"C5", "C#5", "D5", "D#5", "E5", "F5",
	"F#5",
}

var noteSemitoneMap = map[string]int{
	"C": 0, "C#": 1, "DB": 1,
	"D": 2, "D#": 3, "EB": 3,
	"E": 4,
	"F": 5, "F#": 6, "GB": 6,
	"G": 7, "G#": 8, "AB": 8,
	"A": 9, "A#": 10, "BB": 10,
	"B": 11,
}

func parseNotePitch(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	if len(s) >= 2 && (s[0] == 'n' || s[0] == 'N') {
		if n, err := strconv.Atoi(s[1:]); err == nil && n >= 0 && n <= 24 {
			return n, true
		}
	}
	if n, err := strconv.Atoi(s); err == nil {
		if n >= 0 && n <= 24 {
			return n, true
		}
		return 0, false
	}
	up := strings.ToUpper(s)
	if len(up) < 2 {
		return 0, false
	}
	octChar := up[len(up)-1]
	if octChar < '0' || octChar > '9' {
		return 0, false
	}
	oct := int(octChar - '0')
	semi, ok := noteSemitoneMap[up[:len(up)-1]]
	if !ok {
		return 0, false
	}
	// F#3 = 3*12 + 6 = 42 -> pitch 0; F#5 = 5*12 + 6 = 66 -> pitch 24.
	pitch := (oct*12 + semi) - 42
	if pitch < 0 || pitch > 24 {
		return 0, false
	}
	return pitch, true
}

func notePitchName(pitch int) string {
	if pitch >= 0 && pitch < len(noteNamesByPitch) {
		return noteNamesByPitch[pitch]
	}
	return "?"
}

func extractNotePitch(nbt map[string]any) (int, bool) {
	if nbt == nil {
		return 0, false
	}
	raw, ok := nbt["note"]
	if !ok {
		return 0, false
	}
	switch v := raw.(type) {
	case uint8:
		return int(v), true
	case int8:
		return int(v), true
	case uint16:
		return int(v), true
	case int16:
		return int(v), true
	case uint32:
		return int(v), true
	case int32:
		return int(v), true
	case int64:
		return int(v), true
	case int:
		return v, true
	default:
		return 0, false
	}
}

func (b *Bot) isKnownNoteBlockLocked(pos protocol.BlockPos) bool {
	if b.containerTileEntities != nil {
		if nbt := b.containerTileEntities[pos]; nbt != nil {
			if id, ok := nbt["id"].(string); ok && strings.EqualFold(id, "Music") {
				return true
			}
		}
	}
	var rid uint32
	var ok bool
	if b.blockRuntimeIDs != nil {
		rid, ok = b.blockRuntimeIDs[pos]
	}
	if !ok && b.chunkCache != nil && b.chunkCache.IsEnabled() {
		rid, ok = b.chunkCache.BlockAt(pos)
	}
	if ok && b.blockRegistry != nil && b.blockRegistry.IsLoaded() {
		if name, found := b.blockRegistry.ResolveName(rid); found {
			clean := strings.TrimPrefix(strings.ToLower(name), "minecraft:")
			return clean == "noteblock" || clean == "note_block"
		}
	}
	return false
}

func (b *Bot) readNoteBlockPitch(pos protocol.BlockPos) (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.noteBlockPitches != nil {
		if p, ok := b.noteBlockPitches[pos]; ok {
			return p, true
		}
	}
	if b.containerTileEntities == nil {
		return 0, false
	}
	return extractNotePitch(b.containerTileEntities[pos])
}

func (b *Bot) clickNoteBlock(pos protocol.BlockPos) bool {
	b.mu.Lock()
	c := b.conn
	if c == nil {
		b.mu.Unlock()
		return false
	}
	if b.noteBlockUpdated == nil {
		b.noteBlockUpdated = make(chan protocol.BlockPos, 16)
	}
	nbCh := b.noteBlockUpdated
	for len(nbCh) > 0 {
		<-nbCh
	}

	botPos := b.pos
	eyePos := b.pos
	cCenter := mgl32.Vec3{float32(pos.X()) + 0.5, float32(pos.Y()) + 0.5, float32(pos.Z()) + 0.5}
	lookDiff := cCenter.Sub(eyePos)
	yaw := float32(math.Atan2(float64(-lookDiff.X()), float64(lookDiff.Z())) * 180 / math.Pi)
	if yaw < 0 {
		yaw += 360
	}
	hDist := math.Sqrt(float64(lookDiff.X()*lookDiff.X() + lookDiff.Z()*lookDiff.Z()))
	pitch := float32(-math.Atan2(float64(lookDiff.Y()), hDist) * 180 / math.Pi)
	b.facingYaw = yaw
	b.facingPitch = pitch
	b.idleYaw = yaw
	b.idlePitch = pitch

	var rid uint32
	if b.blockRuntimeIDs != nil {
		rid = b.blockRuntimeIDs[pos]
	}
	if rid == 0 && b.chunkCache != nil && b.chunkCache.IsEnabled() {
		rid, _ = b.chunkCache.BlockAt(pos)
	}

	txData := protocol.UseItemTransactionData{
		ActionType:       protocol.UseItemActionClickBlock,
		TriggerType:      protocol.TriggerTypePlayerInput,
		BlockPosition:    pos,
		BlockFace:        1,
		HotBarSlot:       int32(b.hotbarSlot),
		HeldItem:         b.heldItem,
		Position:         botPos,
		ClickedPosition:  mgl32.Vec3{0.5, 1.0, 0.5},
		BlockRuntimeID:   rid,
		ClientPrediction: protocol.ClientPredictionSuccess,
	}
	entityID := b.entityID
	posCopy := pos
	b.noteBlockWaitPos = &posCopy
	b.mu.Unlock()

	defer func() {
		b.mu.Lock()
		if b.noteBlockWaitPos != nil && *b.noteBlockWaitPos == pos {
			b.noteBlockWaitPos = nil
		}
		b.mu.Unlock()
	}()

	_ = c.WritePacket(&packet.InventoryTransaction{TransactionData: &txData})
	_ = c.WritePacket(&packet.Animate{ActionType: packet.AnimateActionSwingArm, EntityRuntimeID: entityID})
	_ = c.Flush()

	deadline := time.Now().Add(350 * time.Millisecond)
	for time.Now().Before(deadline) {
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
		select {
		case updatedPos := <-nbCh:
			if updatedPos == pos {
				return true
			}
		case <-time.After(rem):
			return false
		}
	}
	return false
}

// sendNoteBlockClick writes a single UseItemActionClickBlock + Animate swing without flushing or waiting.
func (b *Bot) sendNoteBlockClick(pos protocol.BlockPos, flush bool) bool {
	b.mu.Lock()
	c := b.conn
	if c == nil {
		b.mu.Unlock()
		return false
	}
	botPos := b.pos
	cCenter := mgl32.Vec3{float32(pos.X()) + 0.5, float32(pos.Y()) + 0.5, float32(pos.Z()) + 0.5}
	lookDiff := cCenter.Sub(botPos)
	yaw := float32(math.Atan2(float64(-lookDiff.X()), float64(lookDiff.Z())) * 180 / math.Pi)
	if yaw < 0 {
		yaw += 360
	}
	hDist := math.Sqrt(float64(lookDiff.X()*lookDiff.X() + lookDiff.Z()*lookDiff.Z()))
	pitch := float32(-math.Atan2(float64(lookDiff.Y()), hDist) * 180 / math.Pi)
	b.facingYaw = yaw
	b.facingPitch = pitch
	b.idleYaw = yaw
	b.idlePitch = pitch

	var rid uint32
	if b.blockRuntimeIDs != nil {
		rid = b.blockRuntimeIDs[pos]
	}
	if rid == 0 && b.chunkCache != nil && b.chunkCache.IsEnabled() {
		rid, _ = b.chunkCache.BlockAt(pos)
	}

	txData := protocol.UseItemTransactionData{
		ActionType:       protocol.UseItemActionClickBlock,
		TriggerType:      protocol.TriggerTypePlayerInput,
		BlockPosition:    pos,
		BlockFace:        1,
		HotBarSlot:       int32(b.hotbarSlot),
		HeldItem:         b.heldItem,
		Position:         botPos,
		ClickedPosition:  mgl32.Vec3{0.5, 1.0, 0.5},
		BlockRuntimeID:   rid,
		ClientPrediction: protocol.ClientPredictionSuccess,
	}
	entityID := b.entityID
	b.mu.Unlock()

	_ = c.WritePacket(&packet.InventoryTransaction{TransactionData: &txData})
	_ = c.WritePacket(&packet.Animate{ActionType: packet.AnimateActionSwingArm, EntityRuntimeID: entityID})
	if flush {
		_ = c.Flush()
	}
	return true
}

func (b *Bot) setFacingLookLocked(pos protocol.BlockPos) {
	cCenter := mgl32.Vec3{float32(pos.X()) + 0.5, float32(pos.Y()) + 0.5, float32(pos.Z()) + 0.5}
	lookDiff := cCenter.Sub(b.pos)
	yaw := float32(math.Atan2(float64(-lookDiff.X()), float64(lookDiff.Z())) * 180 / math.Pi)
	if yaw < 0 {
		yaw += 360
	}
	hDist := math.Sqrt(float64(lookDiff.X()*lookDiff.X() + lookDiff.Z()*lookDiff.Z()))
	pitch := float32(-math.Atan2(float64(lookDiff.Y()), hDist) * 180 / math.Pi)
	b.facingYaw = yaw
	b.facingPitch = pitch
	b.idleYaw = yaw
	b.idlePitch = pitch
}

// queueNoteBlockLeftClick queues StartBreak + AbortBreak inside PlayerAuthInput.BlockActions
// so the server plays the Note Block without kicking for out-of-band PlayerAction packets.
func (b *Bot) queueNoteBlockLeftClick(pos protocol.BlockPos, count int) bool {
	if count <= 0 {
		count = 1
	}
	b.mu.Lock()
	if b.conn == nil {
		b.mu.Unlock()
		return false
	}
	b.setFacingLookLocked(pos)
	for i := 0; i < count; i++ {
		b.noteLeftQueue = append(b.noteLeftQueue, pos)
	}
	b.mu.Unlock()
	return true
}

// queueNoteBlockLeftClicks queues a batch of note block left-clicks under a single lock,
// updating facing direction once toward the last note in the chord.
func (b *Bot) queueNoteBlockLeftClicks(positions []protocol.BlockPos) bool {
	if len(positions) == 0 {
		return true
	}
	b.mu.Lock()
	if b.conn == nil {
		b.mu.Unlock()
		return false
	}
	b.setFacingLookLocked(positions[len(positions)-1])
	b.noteLeftQueue = append(b.noteLeftQueue, positions...)
	b.mu.Unlock()
	return true
}

func (b *Bot) stopNoteSpam() bool {
	b.mu.Lock()
	cancel := b.noteSpamCancel
	b.noteSpamCancel = nil
	b.mu.Unlock()
	if cancel != nil {
		cancel()
		return true
	}
	return false
}

func parseSpamDuration(raw string) (time.Duration, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || s == "0" || s == "inf" || s == "forever" {
		return 0, true
	}
	if d, err := time.ParseDuration(s); err == nil && d >= 0 {
		return d, true
	}
	if secs, err := strconv.ParseFloat(s, 64); err == nil && secs >= 0 {
		return time.Duration(secs * float64(time.Second)), true
	}
	return 0, false
}

// noteCmd handles:
//
//	note <x y z>
//	note <x y z> <0-24|n0-n24|note> [unsafe]
//	note <x y z> spam <dur> <tune|same|left> [bunch]
//	note stopspam
func (b *Bot) noteCmd(args []string) {
	if len(args) >= 1 && (strings.EqualFold(args[0], "stopspam") || strings.EqualFold(args[0], "stop")) {
		if b.stopNoteSpam() {
			b.reply("Stopped note spam.")
		} else {
			b.reply("Note spam is not running.")
		}
		return
	}

	if len(args) < 3 {
		b.reply("Usage: note <x y z> [pitch [unsafe] | spam <dur> <tune|same|left> [bunch]] | note stopspam")
		return
	}
	x, errX := strconv.ParseFloat(args[0], 64)
	y, errY := strconv.ParseFloat(args[1], 64)
	z, errZ := strconv.ParseFloat(args[2], 64)
	if errX != nil || errY != nil || errZ != nil {
		b.reply("Usage: note <x y z> [pitch [unsafe] | spam <dur> <tune|same|left> [bunch]] | note stopspam")
		return
	}
	pos := protocol.BlockPos{int32(math.Floor(x)), int32(math.Floor(y)), int32(math.Floor(z))}

	if len(args) >= 4 && strings.EqualFold(args[3], "spam") {
		if len(args) < 6 || len(args) > 7 {
			b.reply("Usage: note <x y z> spam <dur> <tune|same|left> [bunch]")
			return
		}
		dur, ok := parseSpamDuration(args[4])
		if !ok {
			b.reply(fmt.Sprintf("Invalid duration %q (use e.g. 5, 5s, 500ms, or 0 for forever).", args[4]))
			return
		}
		mode := strings.ToLower(strings.TrimSpace(args[5]))
		var isTune bool
		switch mode {
		case "tune", "right":
			isTune = true
		case "same", "left", "play":
			isTune = false
		default:
			b.reply(fmt.Sprintf("Invalid spam mode %q (use 'tune' or 'same'/'left').", args[5]))
			return
		}
		bunchCount := 1
		if len(args) == 7 {
			arg6 := strings.ToLower(strings.TrimSpace(args[6]))
			if arg6 == "bunch" || arg6 == "unsafe" || arg6 == "true" {
				bunchCount = 8
			} else if n, err := strconv.Atoi(arg6); err == nil && n > 0 {
				if n > 25 {
					n = 25
				}
				bunchCount = n
			} else if arg6 != "false" && arg6 != "single" {
				b.reply("Usage: note <x y z> spam <dur> <tune|same|left> [bunch]")
				return
			}
		}

		b.mu.Lock()
		c := b.conn
		b.mu.Unlock()
		if c == nil {
			b.reply("Cannot spam noteblock: bot is not connected.")
			return
		}

		b.stopNoteSpam()
		ctx, cancel := context.WithCancel(context.Background())
		if dur > 0 {
			ctx, cancel = context.WithTimeout(context.Background(), dur)
		}
		b.mu.Lock()
		b.noteSpamCancel = cancel
		b.mu.Unlock()

		durLabel := "until stopspam"
		if dur > 0 {
			durLabel = dur.String()
		}
		b.reply(fmt.Sprintf("Spamming noteblock at (%d, %d, %d) (%s, bunch=%d, dur=%s).",
			pos.X(), pos.Y(), pos.Z(), mode, bunchCount, durLabel))

		go func() {
			defer cancel()
			ticker := time.NewTicker(50 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					b.mu.Lock()
					b.noteSpamCancel = nil
					b.mu.Unlock()
					return
				case <-ticker.C:
					b.mu.Lock()
					conn := b.conn
					b.mu.Unlock()
					if conn == nil {
						return
					}
					if isTune {
						for i := 0; i < bunchCount; i++ {
							b.sendNoteBlockClick(pos, false)
						}
						_ = conn.Flush()
					} else {
						b.queueNoteBlockLeftClick(pos, bunchCount)
					}
				}
			}
		}()
		return
	}

	if len(args) > 5 {
		b.reply("Usage: note <x y z> [pitch [unsafe] | spam <dur> <tune|same|left> [bunch]] | note stopspam")
		return
	}

	wantTune := len(args) >= 4
	unsafe := false
	targetPitch := 0
	if wantTune {
		var ok bool
		targetPitch, ok = parseNotePitch(args[3])
		if !ok {
			b.reply(fmt.Sprintf("Invalid note %q (use 0-24, n0-n24, or F#3..F#5).", args[3]))
			return
		}
		if len(args) == 5 {
			arg4 := strings.ToLower(strings.TrimSpace(args[4]))
			if arg4 == "unsafe" || arg4 == "fast" {
				unsafe = true
			} else if bVal, err := strconv.ParseBool(arg4); err == nil {
				unsafe = bVal
			} else {
				b.reply("Usage: note <x y z> [0-24 | n0-n24 | note] [unsafe]")
				return
			}
		}
	}

	b.mu.Lock()
	c := b.conn
	if c == nil {
		b.mu.Unlock()
		b.reply("Cannot tune noteblock: bot is not connected.")
		return
	}
	if b.sneaking {
		b.mu.Unlock()
		b.reply("Cannot tune noteblock while sneaking (sneak off first).")
		return
	}
	eyePos := b.pos
	maxReach := float32(5.5)
	if b.gameMode == 1 || b.gameMode == 4 {
		maxReach = 7.0
	}
	center := mgl32.Vec3{float32(pos.X()) + 0.5, float32(pos.Y()) + 0.5, float32(pos.Z()) + 0.5}
	diff := center.Sub(eyePos)
	dist := float32(math.Sqrt(float64(diff.Dot(diff))))
	if dist > maxReach {
		b.mu.Unlock()
		b.reply(fmt.Sprintf("Noteblock at (%d, %d, %d) is too far away (%.1fm, reach %.1fm).", pos.X(), pos.Y(), pos.Z(), dist, maxReach))
		return
	}
	var rid uint32
	var ridKnown bool
	if b.blockRuntimeIDs != nil {
		rid, ridKnown = b.blockRuntimeIDs[pos]
	}
	if !ridKnown && b.chunkCache != nil && b.chunkCache.IsEnabled() {
		rid, ridKnown = b.chunkCache.BlockAt(pos)
	}
	if ridKnown && b.blockRegistry != nil && b.blockRegistry.IsLoaded() {
		if name, ok := b.blockRegistry.ResolveName(rid); ok {
			clean := strings.TrimPrefix(strings.ToLower(name), "minecraft:")
			if clean != "noteblock" && clean != "note_block" {
				b.mu.Unlock()
				b.reply(fmt.Sprintf("Block at (%d, %d, %d) is %s, not a noteblock.", pos.X(), pos.Y(), pos.Z(), name))
				return
			}
		}
	}
	b.mu.Unlock()

	if !wantTune {
		b.queueNoteBlockLeftClick(pos, 1)
		if curPitch, known := b.readNoteBlockPitch(pos); known {
			b.reply(fmt.Sprintf("Played noteblock at (%d, %d, %d) (pitch %d / %s).", pos.X(), pos.Y(), pos.Z(), curPitch, notePitchName(curPitch)))
		} else {
			b.reply(fmt.Sprintf("Played noteblock at (%d, %d, %d).", pos.X(), pos.Y(), pos.Z()))
		}
		return
	}

	curPitch, known := b.readNoteBlockPitch(pos)
	clicks := 0
	if !known {
		if !b.clickNoteBlock(pos) {
			b.reply(fmt.Sprintf("No noteblock data received from (%d, %d, %d).", pos.X(), pos.Y(), pos.Z()))
			return
		}
		clicks++
		curPitch, known = b.readNoteBlockPitch(pos)
		if !known {
			b.reply(fmt.Sprintf("BlockActorData at (%d, %d, %d) has no 'note' tag.", pos.X(), pos.Y(), pos.Z()))
			return
		}
	}

	if curPitch == targetPitch {
		if clicks == 0 {
			b.reply(fmt.Sprintf("Noteblock at (%d, %d, %d) is already at %d (%s).", pos.X(), pos.Y(), pos.Z(), curPitch, notePitchName(curPitch)))
		} else {
			b.reply(fmt.Sprintf("Tuned noteblock at (%d, %d, %d) to %d (%s) in %d click(s).", pos.X(), pos.Y(), pos.Z(), curPitch, notePitchName(curPitch), clicks))
		}
		return
	}

	if unsafe {
		needed := (targetPitch - curPitch + 25) % 25
		b.mu.Lock()
		if b.noteBlockUpdated == nil {
			b.noteBlockUpdated = make(chan protocol.BlockPos, 32)
		}
		nbCh := b.noteBlockUpdated
		for len(nbCh) > 0 {
			<-nbCh
		}
		posCopy := pos
		b.noteBlockWaitPos = &posCopy
		b.mu.Unlock()

		for i := 0; i < needed; i++ {
			b.sendNoteBlockClick(pos, false)
			clicks++
		}
		_ = c.Flush()

		deadline := time.Now().Add(300 * time.Millisecond)
		for time.Now().Before(deadline) {
			if p, ok := b.readNoteBlockPitch(pos); ok {
				curPitch = p
				if curPitch == targetPitch {
					break
				}
			}
			rem := time.Until(deadline)
			if rem <= 0 {
				break
			}
			select {
			case <-nbCh:
			case <-time.After(rem):
			}
		}
		b.mu.Lock()
		if b.noteBlockWaitPos != nil && *b.noteBlockWaitPos == pos {
			b.noteBlockWaitPos = nil
		}
		b.mu.Unlock()

		if p, ok := b.readNoteBlockPitch(pos); ok {
			curPitch = p
		}
		b.reply(fmt.Sprintf("Tuned noteblock at (%d, %d, %d) to %d (%s) in %d click(s) [unsafe].",
			pos.X(), pos.Y(), pos.Z(), curPitch, notePitchName(curPitch), clicks))
		return
	}

	for i := 0; i < 25; i++ {
		if !b.clickNoteBlock(pos) {
			break
		}
		clicks++
		if p, ok := b.readNoteBlockPitch(pos); ok {
			curPitch = p
			if curPitch == targetPitch {
				b.reply(fmt.Sprintf("Tuned noteblock at (%d, %d, %d) to %d (%s) in %d click(s).", pos.X(), pos.Y(), pos.Z(), curPitch, notePitchName(curPitch), clicks))
				return
			}
		}
	}
	b.reply(fmt.Sprintf("Stopped tuning noteblock at (%d, %d, %d): current pitch is %d (%s), target %d (%s).",
		pos.X(), pos.Y(), pos.Z(), curPitch, notePitchName(curPitch), targetPitch, notePitchName(targetPitch)))
}
