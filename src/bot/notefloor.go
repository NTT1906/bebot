package bot

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"bebot/src/config"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

type noteFloorNote struct {
	Inst  int `json:"inst"`
	Pitch int `json:"pitch"`
}

type noteFloorEvent struct {
	Tick    int             `json:"tick"`
	Pitches []int           `json:"pitches"`
	Notes   []noteFloorNote `json:"notes,omitempty"`
}

type noteFloorSong struct {
	Name        string           `json:"name"`
	Author      string           `json:"author"`
	TempoTPS    float64          `json:"tempo_tps"`
	TickMs      int              `json:"tick_ms"`
	UsedPitches []int            `json:"used_pitches"`
	UsedNotes   []noteFloorNote  `json:"used_notes,omitempty"`
	Events      []noteFloorEvent `json:"events"`
}

func noteKey(inst, pitch int) uint32 {
	return (uint32(inst&0xffff) << 16) | uint32(pitch&0xffff)
}

var nbsInstrumentInfo = []struct {
	name       string
	underBlock string
}{
	{"harp", "any/dirt"},
	{"bass", "wood/planks"},
	{"basedrum", "stone"},
	{"snare", "sand/gravel"},
	{"hat", "glass"},
	{"guitar", "wool"},
	{"flute", "clay"},
	{"bell", "gold_block"},
	{"chime", "packed_ice"},
	{"xylophone", "bone_block"},
	{"iron_xylophone", "iron_block"},
	{"cow_bell", "soul_sand"},
	{"didgeridoo", "pumpkin"},
	{"bit", "emerald_block"},
	{"banjo", "hay_block"},
	{"pling", "glowstone"},
}

func noteInstrumentName(inst int) string {
	if inst >= 0 && inst < len(nbsInstrumentInfo) {
		return nbsInstrumentInfo[inst].name
	}
	return fmt.Sprintf("custom_%d", inst)
}

func noteInstrumentUnderBlock(inst int) string {
	if inst >= 0 && inst < len(nbsInstrumentInfo) {
		return nbsInstrumentInfo[inst].underBlock
	}
	return "unknown"
}

// noteblockInstrumentFromUnderBlock maps the block directly beneath a noteblock
// to its NBS/Bedrock instrument ID (0..15).
func noteblockInstrumentFromUnderBlock(blockName string) int {
	b := strings.ToLower(strings.TrimPrefix(blockName, "minecraft:"))
	switch {
	case b == "", b == "air":
		return 0
	case b == "gold_block":
		return 7 // bell
	case b == "clay":
		return 6 // flute
	case b == "packed_ice", b == "blue_ice":
		return 8 // chime
	case strings.Contains(b, "wool"):
		return 5 // guitar
	case b == "bone_block":
		return 9 // xylophone
	case b == "iron_block":
		return 10 // iron_xylophone
	case b == "soul_sand":
		return 11 // cow_bell
	case b == "pumpkin", b == "carved_pumpkin", b == "lit_pumpkin":
		return 12 // didgeridoo
	case b == "emerald_block":
		return 13 // bit
	case b == "hay_block":
		return 14 // banjo
	case b == "glowstone":
		return 15 // pling
	case strings.Contains(b, "sand"), b == "gravel", strings.Contains(b, "concrete_powder"):
		return 3 // snare
	case strings.Contains(b, "glass"), b == "sea_lantern", b == "beacon":
		return 4 // hat
	case strings.Contains(b, "log"), strings.Contains(b, "wood"), strings.Contains(b, "plank"),
		strings.Contains(b, "stem"), strings.Contains(b, "hyphae"), strings.Contains(b, "oak_"),
		strings.Contains(b, "spruce_"), strings.Contains(b, "birch_"), strings.Contains(b, "jungle_"),
		strings.Contains(b, "acacia_"), strings.Contains(b, "mangrove_"), strings.Contains(b, "cherry_"),
		strings.Contains(b, "bamboo"), strings.Contains(b, "fence"), strings.Contains(b, "chest"),
		strings.Contains(b, "barrel"), b == "crafting_table", b == "bookshelf", b == "noteblock":
		return 1 // bass
	case strings.Contains(b, "stone"), strings.Contains(b, "deepslate"), strings.Contains(b, "granite"),
		strings.Contains(b, "diorite"), strings.Contains(b, "andesite"), strings.Contains(b, "brick"),
		strings.Contains(b, "netherrack"), strings.Contains(b, "basalt"), strings.Contains(b, "blackstone"),
		strings.Contains(b, "obsidian"), strings.Contains(b, "concrete"), strings.Contains(b, "terracotta"),
		strings.Contains(b, "quartz"), strings.Contains(b, "prismarine"), strings.Contains(b, "purpur"),
		strings.Contains(b, "end_stone"), strings.Contains(b, "ore"), b == "bedrock", b == "tuff":
		return 2 // basedrum
	default:
		return 0 // harp
	}
}

func loadNoteFloorSong(path string) (noteFloorSong, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return noteFloorSong{}, err
	}
	if strings.HasSuffix(strings.ToLower(strings.TrimSpace(path)), ".nbs") {
		return parseNBSSong(data, path)
	}
	var song noteFloorSong
	if err := json.Unmarshal(data, &song); err != nil {
		return noteFloorSong{}, err
	}
	if song.TickMs <= 0 {
		if song.TempoTPS > 0 {
			song.TickMs = int(math.Round(1000.0 / song.TempoTPS))
		}
		if song.TickMs <= 0 {
			song.TickMs = 100
		}
	}
	if len(song.UsedPitches) == 0 {
		seen := make(map[int]bool)
		for _, ev := range song.Events {
			for _, p := range ev.Pitches {
				if p >= 0 && p <= 24 && !seen[p] {
					seen[p] = true
					song.UsedPitches = append(song.UsedPitches, p)
				}
			}
		}
		sort.Ints(song.UsedPitches)
	}
	if len(song.UsedNotes) == 0 {
		seenN := make(map[uint32]bool)
		for i := range song.Events {
			ev := &song.Events[i]
			if len(ev.Notes) == 0 {
				for _, p := range ev.Pitches {
					ev.Notes = append(ev.Notes, noteFloorNote{Inst: 0, Pitch: p})
				}
			}
			for _, n := range ev.Notes {
				k := noteKey(n.Inst, n.Pitch)
				if !seenN[k] {
					seenN[k] = true
					song.UsedNotes = append(song.UsedNotes, n)
				}
			}
		}
		sort.Slice(song.UsedNotes, func(i, j int) bool {
			if song.UsedNotes[i].Inst != song.UsedNotes[j].Inst {
				return song.UsedNotes[i].Inst < song.UsedNotes[j].Inst
			}
			return song.UsedNotes[i].Pitch < song.UsedNotes[j].Pitch
		})
	}
	return song, nil
}

func foldNBSKeyToPitch(key int) int {
	p := key - 33
	for p < 0 {
		p += 12
	}
	for p > 24 {
		p -= 12
	}
	return p
}

func parseNBSSong(data []byte, path string) (noteFloorSong, error) {
	r := bytes.NewReader(data)
	readU8 := func() (uint8, error) {
		var v uint8
		err := binary.Read(r, binary.LittleEndian, &v)
		return v, err
	}
	readI16 := func() (int16, error) {
		var v int16
		err := binary.Read(r, binary.LittleEndian, &v)
		return v, err
	}
	readU16 := func() (uint16, error) {
		var v uint16
		err := binary.Read(r, binary.LittleEndian, &v)
		return v, err
	}
	readI32 := func() (int32, error) {
		var v int32
		err := binary.Read(r, binary.LittleEndian, &v)
		return v, err
	}
	readStr := func() (string, error) {
		n, err := readI32()
		if err != nil {
			return "", err
		}
		if n <= 0 {
			return "", nil
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", err
		}
		return string(buf), nil
	}

	first, err := readI16()
	if err != nil {
		return noteFloorSong{}, err
	}
	var version uint8
	var layerCount uint16
	if first == 0 {
		version, err = readU8()
		if err != nil {
			return noteFloorSong{}, err
		}
		if _, err := readU8(); err != nil {
			return noteFloorSong{}, err
		}
		if version >= 3 {
			if _, err := readU16(); err != nil {
				return noteFloorSong{}, err
			}
		}
		layerCount, err = readU16()
		if err != nil {
			return noteFloorSong{}, err
		}
	} else {
		layerCount, err = readU16()
		if err != nil {
			return noteFloorSong{}, err
		}
	}

	name, err := readStr()
	if err != nil {
		return noteFloorSong{}, err
	}
	author, err := readStr()
	if err != nil {
		return noteFloorSong{}, err
	}
	if _, err := readStr(); err != nil {
		return noteFloorSong{}, err
	}
	if _, err := readStr(); err != nil {
		return noteFloorSong{}, err
	}
	tempoRaw, err := readU16()
	if err != nil {
		return noteFloorSong{}, err
	}
	tempoTPS := float64(tempoRaw) / 100.0
	if tempoTPS < 0.25 {
		tempoTPS = 0.25
	}
	tickMs := int(math.Round(1000.0 / tempoTPS))
	if tickMs < 10 {
		tickMs = 10
	}

	for i := 0; i < 3; i++ {
		if _, err := readU8(); err != nil {
			return noteFloorSong{}, err
		}
	}
	for i := 0; i < 5; i++ {
		if _, err := readI32(); err != nil {
			return noteFloorSong{}, err
		}
	}
	if _, err := readStr(); err != nil {
		return noteFloorSong{}, err
	}
	if version >= 4 {
		if _, err := readU8(); err != nil {
			return noteFloorSong{}, err
		}
		if _, err := readU8(); err != nil {
			return noteFloorSong{}, err
		}
		if _, err := readU16(); err != nil {
			return noteFloorSong{}, err
		}
	}

	type rawNBSNote struct {
		tick  int
		layer int
		inst  int
		pitch int
	}
	var rawNotes []rawNBSNote
	tick := -1

	for {
		tickJump, err := readU16()
		if err != nil {
			return noteFloorSong{}, err
		}
		if tickJump == 0 {
			break
		}
		tick += int(tickJump)
		layer := -1

		for {
			layerJump, err := readU16()
			if err != nil {
				return noteFloorSong{}, err
			}
			if layerJump == 0 {
				break
			}
			layer += int(layerJump)
			instU8, err := readU8()
			if err != nil {
				return noteFloorSong{}, err
			}
			key, err := readU8()
			if err != nil {
				return noteFloorSong{}, err
			}
			velocity := uint8(100)
			if version >= 4 {
				velocity, err = readU8()
				if err != nil {
					return noteFloorSong{}, err
				}
				if _, err := readU8(); err != nil {
					return noteFloorSong{}, err
				}
				if _, err := readI16(); err != nil {
					return noteFloorSong{}, err
				}
			}
			if velocity == 0 {
				continue
			}

			rawNotes = append(rawNotes, rawNBSNote{
				tick:  tick,
				layer: layer,
				inst:  int(instU8),
				pitch: foldNBSKeyToPitch(int(key)),
			})
		}
	}

	type nbsLayerInfo struct {
		lock uint8
		vol  uint8
	}
	layers := make([]nbsLayerInfo, int(layerCount))
	for i := range layers {
		layers[i].vol = 100
	}
	hasSolo := false
	for i := 0; i < int(layerCount) && r.Len() > 0; i++ {
		if _, err := readStr(); err != nil {
			break
		}
		if version >= 4 {
			lk, err := readU8()
			if err != nil {
				break
			}
			layers[i].lock = lk
			if lk == 2 {
				hasSolo = true
			}
		}
		vol, err := readU8()
		if err != nil {
			break
		}
		layers[i].vol = vol
		if version >= 2 {
			if _, err := readU8(); err != nil {
				break
			}
		}
	}

	tickPitches := make(map[int][]int)
	tickSeen := make(map[int]map[int]bool)
	tickNotes := make(map[int][]noteFloorNote)
	tickNoteSeen := make(map[int]map[uint32]bool)
	usedSet := make(map[int]bool)
	usedNoteSet := make(map[uint32]noteFloorNote)

	for _, rn := range rawNotes {
		if rn.layer >= 0 && rn.layer < len(layers) {
			li := layers[rn.layer]
			if li.vol == 0 || li.lock == 1 || (hasSolo && li.lock != 2) {
				continue
			}
		}
		usedSet[rn.pitch] = true
		nk := noteKey(rn.inst, rn.pitch)
		noteObj := noteFloorNote{Inst: rn.inst, Pitch: rn.pitch}
		usedNoteSet[nk] = noteObj

		if tickSeen[rn.tick] == nil {
			tickSeen[rn.tick] = make(map[int]bool)
		}
		if !tickSeen[rn.tick][rn.pitch] {
			tickSeen[rn.tick][rn.pitch] = true
			tickPitches[rn.tick] = append(tickPitches[rn.tick], rn.pitch)
		}

		if tickNoteSeen[rn.tick] == nil {
			tickNoteSeen[rn.tick] = make(map[uint32]bool)
		}
		if !tickNoteSeen[rn.tick][nk] {
			tickNoteSeen[rn.tick][nk] = true
			tickNotes[rn.tick] = append(tickNotes[rn.tick], noteObj)
		}
	}

	ticks := make([]int, 0, len(tickPitches))
	for t := range tickPitches {
		ticks = append(ticks, t)
	}
	sort.Ints(ticks)

	events := make([]noteFloorEvent, 0, len(ticks))
	for _, t := range ticks {
		ps := tickPitches[t]
		sort.Ints(ps)
		ns := tickNotes[t]
		sort.Slice(ns, func(i, j int) bool {
			if ns[i].Inst != ns[j].Inst {
				return ns[i].Inst < ns[j].Inst
			}
			return ns[i].Pitch < ns[j].Pitch
		})
		events = append(events, noteFloorEvent{Tick: t, Pitches: ps, Notes: ns})
	}

	used := make([]int, 0, len(usedSet))
	for p := range usedSet {
		used = append(used, p)
	}
	sort.Ints(used)

	usedNotes := make([]noteFloorNote, 0, len(usedNoteSet))
	for _, n := range usedNoteSet {
		usedNotes = append(usedNotes, n)
	}
	sort.Slice(usedNotes, func(i, j int) bool {
		if usedNotes[i].Inst != usedNotes[j].Inst {
			return usedNotes[i].Inst < usedNotes[j].Inst
		}
		return usedNotes[i].Pitch < usedNotes[j].Pitch
	})

	if strings.TrimSpace(name) == "" {
		name = path
	}

	return noteFloorSong{
		Name:        name,
		Author:      author,
		TempoTPS:    tempoTPS,
		TickMs:      tickMs,
		UsedPitches: used,
		UsedNotes:   usedNotes,
		Events:      events,
	}, nil
}

func (b *Bot) stopNoteFloor() bool {
	b.mu.Lock()
	cancel := b.noteFloorCancel
	done := b.noteFloorDone
	if cancel != nil {
		b.noteFloorGen++
		b.noteFloorCancel = nil
		b.noteFloorDone = nil
	}
	b.noteLeftQueue = nil
	b.mu.Unlock()
	if cancel != nil {
		cancel()
		if done != nil {
			select {
			case <-done:
			case <-time.After(500 * time.Millisecond):
			}
		}
		return true
	}
	return false
}

func (b *Bot) noteBlockInstrumentAt(pos protocol.BlockPos) int {
	under := protocol.BlockPos{pos.X(), pos.Y() - 1, pos.Z()}
	b.mu.Lock()
	cc := b.chunkCache
	reg := b.blockRegistry
	rid, ok := b.blockRuntimeIDs[under]
	b.mu.Unlock()
	if !ok && cc != nil && cc.IsEnabled() {
		rid, ok = cc.BlockAt(under)
	}
	if !ok || reg == nil || !reg.IsLoaded() {
		return 0
	}
	name, ok := reg.ResolveName(rid)
	if !ok {
		return 0
	}
	return noteblockInstrumentFromUnderBlock(name)
}

func (b *Bot) scanNoteFloorBlocks(radius int) ([]protocol.BlockPos, error) {
	if radius <= 0 {
		radius = 5
	}
	if radius > 7 {
		radius = 7
	}

	b.mu.Lock()
	eyePos := b.pos
	cc := b.chunkCache
	reg := b.blockRegistry
	maxReach := float32(5.5)
	if b.gameMode == 1 || b.gameMode == 4 {
		maxReach = 7.0
	}
	b.mu.Unlock()

	if cc == nil || !cc.IsEnabled() {
		return nil, fmt.Errorf("chunk cache not loaded (run 'chunk load' first or use 'notefloor set <x1 y1 z1> <x2 y2 z2>')")
	}
	if reg == nil || !reg.IsLoaded() {
		return nil, fmt.Errorf("block palette not loaded (run 'palette load' first)")
	}

	cx := int32(math.Floor(float64(eyePos.X())))
	cy := int32(math.Floor(float64(eyePos.Y())))
	cz := int32(math.Floor(float64(eyePos.Z())))
	r := int32(radius)

	type distBlock struct {
		pos  protocol.BlockPos
		dist float32
	}
	var found []distBlock
	for y := cy - r; y <= cy+r; y++ {
		for x := cx - r; x <= cx+r; x++ {
			for z := cz - r; z <= cz+r; z++ {
				pos := protocol.BlockPos{x, y, z}
				center := mgl32.Vec3{float32(x) + 0.5, float32(y) + 0.5, float32(z) + 0.5}
				diff := center.Sub(eyePos)
				dist := float32(math.Sqrt(float64(diff.Dot(diff))))
				if dist > maxReach {
					continue
				}
				rid, ok := cc.BlockAt(pos)
				if !ok {
					continue
				}
				name, ok := reg.ResolveName(rid)
				if !ok {
					continue
				}
				clean := strings.TrimPrefix(strings.ToLower(name), "minecraft:")
				if clean == "noteblock" || clean == "note_block" {
					found = append(found, distBlock{pos: pos, dist: dist})
				}
			}
		}
	}

	sort.Slice(found, func(i, j int) bool {
		if found[i].dist != found[j].dist {
			return found[i].dist < found[j].dist
		}
		if found[i].pos.Y() != found[j].pos.Y() {
			return found[i].pos.Y() < found[j].pos.Y()
		}
		if found[i].pos.X() != found[j].pos.X() {
			return found[i].pos.X() < found[j].pos.X()
		}
		return found[i].pos.Z() < found[j].pos.Z()
	})

	blocks := make([]protocol.BlockPos, len(found))
	for i, fb := range found {
		blocks[i] = fb.pos
	}
	return blocks, nil
}

func (b *Bot) ensureNoteFloorBlocks() ([]protocol.BlockPos, error) {
	b.mu.Lock()
	blocks := append([]protocol.BlockPos(nil), b.noteFloorBlocks...)
	b.mu.Unlock()
	if len(blocks) > 0 {
		return blocks, nil
	}
	scanned, err := b.scanNoteFloorBlocks(5)
	if err != nil {
		return nil, err
	}
	if len(scanned) == 0 {
		return nil, fmt.Errorf("no note blocks found within reach")
	}
	b.mu.Lock()
	b.noteFloorBlocks = append([]protocol.BlockPos(nil), scanned...)
	b.mu.Unlock()
	return scanned, nil
}

func (b *Bot) tuneNoteFloorMono(ctx context.Context, song noteFloorSong, unsafe bool) (map[int]protocol.BlockPos, []int, error) {
	blocks, err := b.ensureNoteFloorBlocks()
	if err != nil {
		return nil, nil, err
	}
	b.mu.Lock()
	existingMap := make(map[int]protocol.BlockPos, len(b.noteFloorMap))
	for k, v := range b.noteFloorMap {
		existingMap[k] = v
	}
	b.mu.Unlock()

	usedBlocks := make(map[protocol.BlockPos]bool)
	result := make(map[int]protocol.BlockPos)
	var needAssign []int
	for _, p := range song.UsedPitches {
		if pos, ok := existingMap[p]; ok {
			if cur, known := b.readNoteBlockPitch(pos); known && cur == p {
				result[p] = pos
				usedBlocks[pos] = true
				continue
			}
		}
		needAssign = append(needAssign, p)
	}

	var stillNeed []int
	for _, p := range needAssign {
		matched := false
		for _, pos := range blocks {
			if usedBlocks[pos] {
				continue
			}
			if cur, known := b.readNoteBlockPitch(pos); known && cur == p {
				result[p] = pos
				usedBlocks[pos] = true
				matched = true
				break
			}
		}
		if !matched {
			stillNeed = append(stillNeed, p)
		}
	}

	var skipped []int
	availIdx := 0
	for _, p := range stillNeed {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		for availIdx < len(blocks) && usedBlocks[blocks[availIdx]] {
			availIdx++
		}
		if availIdx >= len(blocks) {
			skipped = append(skipped, p)
			continue
		}
		pos := blocks[availIdx]
		availIdx++
		usedBlocks[pos] = true

		if err := b.tuneSingleBlockToPitch(ctx, pos, p, unsafe); err != nil {
			return nil, nil, err
		}
		result[p] = pos
	}

	b.mu.Lock()
	b.noteFloorMap = result
	b.mu.Unlock()
	return result, skipped, nil
}

func (b *Bot) tuneNoteFloorMultiple(ctx context.Context, song noteFloorSong, unsafe bool) (map[uint32]protocol.BlockPos, []noteFloorNote, error) {
	blocks, err := b.ensureNoteFloorBlocks()
	if err != nil {
		return nil, nil, err
	}

	// Group available floor noteblocks by their underlying block's instrument.
	byInst := make(map[int][]protocol.BlockPos)
	blockInst := make(map[protocol.BlockPos]int, len(blocks))
	for _, pos := range blocks {
		inst := b.noteBlockInstrumentAt(pos)
		byInst[inst] = append(byInst[inst], pos)
		blockInst[pos] = inst
	}

	b.mu.Lock()
	existingMulti := make(map[uint32]protocol.BlockPos, len(b.noteFloorMultiMap))
	for k, v := range b.noteFloorMultiMap {
		existingMulti[k] = v
	}
	b.mu.Unlock()

	usedBlocks := make(map[protocol.BlockPos]bool)
	result := make(map[uint32]protocol.BlockPos)
	var needAssign []noteFloorNote

	for _, n := range song.UsedNotes {
		k := noteKey(n.Inst, n.Pitch)
		if pos, ok := existingMulti[k]; ok {
			if bInst, has := blockInst[pos]; has && bInst == n.Inst {
				if cur, known := b.readNoteBlockPitch(pos); known && cur == n.Pitch {
					result[k] = pos
					usedBlocks[pos] = true
					continue
				}
			}
		}
		needAssign = append(needAssign, n)
	}

	var stillNeed []noteFloorNote
	for _, n := range needAssign {
		k := noteKey(n.Inst, n.Pitch)
		matched := false
		for _, pos := range byInst[n.Inst] {
			if usedBlocks[pos] {
				continue
			}
			if cur, known := b.readNoteBlockPitch(pos); known && cur == n.Pitch {
				result[k] = pos
				usedBlocks[pos] = true
				matched = true
				break
			}
		}
		if !matched {
			stillNeed = append(stillNeed, n)
		}
	}

	var skipped []noteFloorNote
	instCursor := make(map[int]int)
	for _, n := range stillNeed {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		cands := byInst[n.Inst]
		idx := instCursor[n.Inst]
		for idx < len(cands) && usedBlocks[cands[idx]] {
			idx++
		}
		instCursor[n.Inst] = idx
		if idx >= len(cands) {
			skipped = append(skipped, n)
			continue
		}
		pos := cands[idx]
		instCursor[n.Inst] = idx + 1
		usedBlocks[pos] = true

		if err := b.tuneSingleBlockToPitch(ctx, pos, n.Pitch, unsafe); err != nil {
			return nil, nil, err
		}
		result[noteKey(n.Inst, n.Pitch)] = pos
	}

	b.mu.Lock()
	b.noteFloorMultiMap = result
	b.mu.Unlock()
	return result, skipped, nil
}

func (b *Bot) tuneSingleBlockToPitch(ctx context.Context, pos protocol.BlockPos, targetPitch int, unsafe bool) error {
	curPitch, known := b.readNoteBlockPitch(pos)
	if !known {
		if !b.clickNoteBlock(pos) {
			return fmt.Errorf("no BlockEvent/BlockActorData from noteblock at (%d, %d, %d)", pos.X(), pos.Y(), pos.Z())
		}
		curPitch, known = b.readNoteBlockPitch(pos)
		if !known {
			return fmt.Errorf("could not read pitch at (%d, %d, %d)", pos.X(), pos.Y(), pos.Z())
		}
	}
	if curPitch == targetPitch {
		return nil
	}

	if unsafe {
		needed := (targetPitch - curPitch + 25) % 25
		b.mu.Lock()
		c := b.conn
		if c == nil {
			b.mu.Unlock()
			return fmt.Errorf("not connected")
		}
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
		}
		_ = c.Flush()

		deadline := time.Now().Add(300 * time.Millisecond)
		for time.Now().Before(deadline) {
			if p, ok := b.readNoteBlockPitch(pos); ok && p == targetPitch {
				break
			}
			rem := time.Until(deadline)
			if rem <= 0 {
				break
			}
			select {
			case <-ctx.Done():
				b.mu.Lock()
				b.noteBlockWaitPos = nil
				b.mu.Unlock()
				return ctx.Err()
			case <-nbCh:
			case <-time.After(rem):
			}
		}
		b.mu.Lock()
		if b.noteBlockWaitPos != nil && *b.noteBlockWaitPos == pos {
			b.noteBlockWaitPos = nil
		}
		b.mu.Unlock()
		return nil
	}

	for i := 0; i < 25; i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !b.clickNoteBlock(pos) {
			return fmt.Errorf("timeout tuning (%d, %d, %d)", pos.X(), pos.Y(), pos.Z())
		}
		if p, ok := b.readNoteBlockPitch(pos); ok && p == targetPitch {
			return nil
		}
	}
	return nil
}

func (b *Bot) analyseNoteFloorSong(songPath string, doScan bool) {
	song, err := loadNoteFloorSong(songPath)
	if err != nil {
		b.reply("[NoteFloor] Failed to load song: " + err.Error())
		return
	}

	byInst := make(map[int][]int)
	var insts []int
	for _, n := range song.UsedNotes {
		if _, exists := byInst[n.Inst]; !exists {
			insts = append(insts, n.Inst)
		}
		byInst[n.Inst] = append(byInst[n.Inst], n.Pitch)
	}
	sort.Ints(insts)

	b.reply(fmt.Sprintf("[NoteFloor] %q | %.2f TPS | %d events | mono needs %d block(s) | multiple needs %d block(s)",
		song.Name, song.TempoTPS, len(song.Events), len(song.UsedPitches), len(song.UsedNotes)))

	var parts []string
	for _, inst := range insts {
		ps := byInst[inst]
		sort.Ints(ps)
		pStrs := make([]string, len(ps))
		for i, p := range ps {
			pStrs[i] = strconv.Itoa(p)
		}
		parts = append(parts, fmt.Sprintf("%s(%d, under=%s) x%d [%s]",
			noteInstrumentName(inst), inst, noteInstrumentUnderBlock(inst), len(ps), strings.Join(pStrs, ",")))
	}
	if len(parts) > 0 {
		b.reply("[NoteFloor] Instruments: " + strings.Join(parts, " | "))
	}

	if !doScan {
		return
	}

	blocks, err := b.scanNoteFloorBlocks(5)
	if err != nil {
		b.reply("[NoteFloor] Scan failed: " + err.Error())
		return
	}

	haveByInst := make(map[int]int)
	for _, pos := range blocks {
		haveByInst[b.noteBlockInstrumentAt(pos)]++
	}

	totalMissing := 0
	vanillaNeeded := 0
	customIgnored := 0
	var missingParts []string
	for _, inst := range insts {
		need := len(byInst[inst])
		if inst < 0 || inst > 15 {
			customIgnored += need
			continue
		}
		vanillaNeeded += need
		have := haveByInst[inst]
		if have < need {
			missing := need - have
			totalMissing += missing
			missingParts = append(missingParts, fmt.Sprintf("%s(%s) +%d (%d/%d)",
				noteInstrumentName(inst), noteInstrumentUnderBlock(inst), missing, have, need))
		}
	}

	customNote := ""
	if customIgnored > 0 {
		customNote = fmt.Sprintf(" (%d custom >15 ignored)", customIgnored)
	}
	if totalMissing == 0 {
		b.reply(fmt.Sprintf("[NoteFloor] Scan (%d blocks): all %d required note(s) covered (0 to add)%s.",
			len(blocks), vanillaNeeded, customNote))
	} else {
		b.reply(fmt.Sprintf("[NoteFloor] Scan (%d blocks): need to add %d block(s)%s: %s",
			len(blocks), totalMissing, customNote, strings.Join(missingParts, " | ")))
	}
}

func parseNoteInstrumentArg(raw string) (int, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if n, err := strconv.Atoi(s); err == nil {
		if n >= 0 && n <= 15 {
			return n, true
		}
		return 0, false
	}
	for i := 0; i <= 15; i++ {
		if strings.EqualFold(noteInstrumentName(i), s) {
			return i, true
		}
	}
	switch s {
	case "wood", "planks":
		return 1, true
	case "stone":
		return 2, true
	case "sand", "gravel":
		return 3, true
	case "glass":
		return 4, true
	case "wool":
		return 5, true
	case "clay":
		return 6, true
	case "gold", "gold_block":
		return 7, true
	case "ice", "packed_ice", "blue_ice":
		return 8, true
	case "bone", "bone_block":
		return 9, true
	case "iron", "iron_block":
		return 10, true
	case "soul_sand":
		return 11, true
	case "pumpkin":
		return 12, true
	case "emerald", "emerald_block":
		return 13, true
	case "hay", "hay_block":
		return 14, true
	case "glowstone":
		return 15, true
	}
	return 0, false
}

func (b *Bot) blockNameAt(pos protocol.BlockPos) (string, bool) {
	b.mu.Lock()
	cc := b.chunkCache
	reg := b.blockRegistry
	rid, ok := b.blockRuntimeIDs[pos]
	isAir := b.isAirRuntimeIDLocked(rid)
	b.mu.Unlock()
	if !ok && cc != nil && cc.IsEnabled() {
		rid, ok = cc.BlockAt(pos)
		if ok {
			b.mu.Lock()
			isAir = b.isAirRuntimeIDLocked(rid)
			b.mu.Unlock()
		}
	}
	if !ok {
		return "", false
	}
	if isAir {
		return "air", true
	}
	if reg == nil || !reg.IsLoaded() {
		return "", false
	}
	name, ok := reg.ResolveName(rid)
	if !ok {
		return "", false
	}
	return strings.TrimPrefix(strings.ToLower(name), "minecraft:"), true
}

func (b *Bot) breakBlockWait(ctx context.Context, pos protocol.BlockPos) bool {
	if name, ok := b.blockNameAt(pos); ok && (name == "" || name == "air") {
		return true
	}
	b.mu.Lock()
	b.breakUntilAir = true
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.breakUntilAir = false
		stillBreaking := b.breakTarget != nil
		b.mu.Unlock()
		if stillBreaking {
			b.stopBreaking()
		}
	}()
	b.startBreaking(pos, true, false)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			b.stopBreaking()
			return false
		}
		if name, ok := b.blockNameAt(pos); ok && (name == "" || name == "air") {
			b.stopBreaking()
			select {
			case <-ctx.Done():
				return false
			case <-time.After(60 * time.Millisecond):
			}
			return true
		}
		select {
		case <-ctx.Done():
			b.stopBreaking()
			return false
		case <-time.After(50 * time.Millisecond):
		}
	}
	b.stopBreaking()
	name, ok := b.blockNameAt(pos)
	return ok && (name == "" || name == "air")
}

func (b *Bot) selectBlockForBuild(matchFn func(cleanName string) bool) (string, bool) {
	b.mu.Lock()
	c := b.conn
	if c == nil {
		b.mu.Unlock()
		return "", false
	}
	for slot := 0; slot < 9; slot++ {
		item := b.inventory[slot]
		if item.Stack.Count == 0 {
			continue
		}
		name := b.itemNameLocked(item.Stack.ItemType.NetworkID)
		clean := strings.TrimPrefix(strings.ToLower(name), "minecraft:")
		if isPlaceableBlockItem(name, item) && matchFn(clean) {
			b.mu.Unlock()
			b.selectHotbarQuiet(byte(slot))
			return clean, true
		}
	}

	srcSlot := -1
	matchedName := ""
	emptyHotbar := -1
	for slot := 0; slot < 9; slot++ {
		if b.inventory[slot].Stack.Count == 0 {
			emptyHotbar = slot
			break
		}
	}
	if emptyHotbar < 0 {
		emptyHotbar = 8
	}
	for slot := 9; slot < 36; slot++ {
		item := b.inventory[slot]
		if item.Stack.Count == 0 {
			continue
		}
		name := b.itemNameLocked(item.Stack.ItemType.NetworkID)
		clean := strings.TrimPrefix(strings.ToLower(name), "minecraft:")
		if isPlaceableBlockItem(name, item) && matchFn(clean) {
			srcSlot = slot
			matchedName = clean
			break
		}
	}
	b.mu.Unlock()

	if srcSlot < 0 {
		return "", false
	}
	if !b.swapOrMoveSlot(c, srcSlot, emptyHotbar) {
		return "", false
	}
	b.selectHotbarQuiet(byte(emptyHotbar))
	time.Sleep(50 * time.Millisecond)
	return matchedName, true
}

func (b *Bot) placeBlockWithMatch(ctx context.Context, pos protocol.BlockPos, matchFn func(cleanName string) bool, missingDesc string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if _, ok := b.selectBlockForBuild(matchFn); !ok {
		return fmt.Errorf("missing %s in inventory", missingDesc)
	}
	if !b.placeBlockInternal(pos, true) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
		if cur, known := b.blockNameAt(pos); known && matchFn(cur) {
			return nil
		}
		if _, ok := b.selectBlockForBuild(matchFn); !ok {
			return fmt.Errorf("missing %s in inventory", missingDesc)
		}
		if !b.placeBlockInternal(pos, true) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(150 * time.Millisecond):
			}
			if cur, known := b.blockNameAt(pos); known && matchFn(cur) {
				return nil
			}
			return fmt.Errorf("place failed at (%d,%d,%d)", pos.X(), pos.Y(), pos.Z())
		}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(100 * time.Millisecond):
	}
	return nil
}

func isGravityBlock(cleanName string) bool {
	b := strings.TrimPrefix(strings.ToLower(cleanName), "minecraft:")
	if b == "soul_sand" || b == "sandstone" || b == "red_sandstone" || strings.HasPrefix(b, "smooth_sandstone") || strings.HasPrefix(b, "chiseled_sandstone") || strings.HasPrefix(b, "cut_sandstone") {
		return false
	}
	return b == "sand" || b == "red_sand" || b == "gravel" || strings.Contains(b, "concrete_powder")
}

func (b *Bot) buildNoteBlockSpot(ctx context.Context, pos protocol.BlockPos, inst int) error {
	above := protocol.BlockPos{pos.X(), pos.Y() + 1, pos.Z()}
	if name, ok := b.blockNameAt(above); ok && name != "" && name != "air" {
		if !b.breakBlockWait(ctx, above) {
			return fmt.Errorf("failed clearing block above (%d,%d,%d)", above.X(), above.Y(), above.Z())
		}
	}

	under := protocol.BlockPos{pos.X(), pos.Y() - 1, pos.Z()}
	underName, underKnown := b.blockNameAt(under)
	needUnderReplace := !underKnown || underName == "" || underName == "air" ||
		noteblockInstrumentFromUnderBlock(underName) != inst

	if needUnderReplace {
		if curName, ok := b.blockNameAt(pos); ok && curName != "" && curName != "air" && curName != "noteblock" && curName != "note_block" {
			if !b.breakBlockWait(ctx, pos) {
				return fmt.Errorf("failed breaking (%d,%d,%d)", pos.X(), pos.Y(), pos.Z())
			}
		}
		if underKnown && underName != "" && underName != "air" {
			if !b.breakBlockWait(ctx, under) {
				return fmt.Errorf("failed breaking under-block (%d,%d,%d)", under.X(), under.Y(), under.Z())
			}
		}
		if inst == 3 {
			support := protocol.BlockPos{pos.X(), pos.Y() - 2, pos.Z()}
			if supName, supKnown := b.blockNameAt(support); !supKnown || supName == "" || supName == "air" {
				supportMatch := func(clean string) bool {
					return clean != "noteblock" && clean != "note_block" && !isGravityBlock(clean)
				}
				if err := b.placeBlockWithMatch(ctx, support, supportMatch, "solid support block"); err != nil {
					return fmt.Errorf("%s (%v)", noteInstrumentName(inst), err)
				}
			}
		}
		underMatch := func(clean string) bool {
			if clean == "noteblock" || clean == "note_block" {
				return false
			}
			return noteblockInstrumentFromUnderBlock(clean) == inst
		}
		if err := b.placeBlockWithMatch(ctx, under, underMatch, fmt.Sprintf("%s (%s) block", noteInstrumentName(inst), noteInstrumentUnderBlock(inst))); err != nil {
			return err
		}
	}

	curName, curKnown := b.blockNameAt(pos)
	if !curKnown || (curName != "noteblock" && curName != "note_block") {
		if curKnown && curName != "" && curName != "air" {
			if !b.breakBlockWait(ctx, pos) {
				return fmt.Errorf("failed breaking (%d,%d,%d)", pos.X(), pos.Y(), pos.Z())
			}
		}
		nbMatch := func(clean string) bool {
			return clean == "noteblock" || clean == "note_block"
		}
		if err := b.placeBlockWithMatch(ctx, pos, nbMatch, "noteblock"); err != nil {
			return err
		}
	}
	return nil
}

func (b *Bot) startNoteFloorBuild(args []string) {
	type buildReq struct {
		inst  int
		count int
	}
	var reqs []buildReq
	var label string

	if len(args) == 2 {
		if inst, ok := parseNoteInstrumentArg(args[0]); ok {
			if cnt, err := strconv.Atoi(args[1]); err == nil && cnt > 0 {
				reqs = []buildReq{{inst: inst, count: cnt}}
				label = fmt.Sprintf("%s x%d", noteInstrumentName(inst), cnt)
			}
		}
	}

	var song noteFloorSong
	isSong := len(reqs) == 0
	if isSong {
		songPath := strings.Trim(strings.Join(args, " "), "\"'")
		var err error
		song, err = loadNoteFloorSong(songPath)
		if err != nil {
			b.reply("[NoteFloor] Failed to load song: " + err.Error())
			return
		}
		label = fmt.Sprintf("%q", song.Name)
	}

	b.stopNoteFloor()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	b.mu.Lock()
	b.noteFloorGen++
	myGen := b.noteFloorGen
	b.noteFloorCancel = cancel
	b.noteFloorDone = done
	b.mu.Unlock()

	go func() {
		defer func() {
			cancel()
			b.mu.Lock()
			if b.noteFloorGen == myGen {
				b.noteFloorCancel = nil
				b.noteFloorDone = nil
			}
			b.mu.Unlock()
			close(done)
		}()

		existing, err := b.scanNoteFloorBlocks(5)
		if err != nil {
			b.reply("[NoteFloor] Build failed: " + err.Error())
			return
		}

		haveByInst := make(map[int]int)
		existingMap := make(map[protocol.BlockPos]bool, len(existing))
		yCounts := make(map[int32]int)
		for _, pos := range existing {
			existingMap[pos] = true
			haveByInst[b.noteBlockInstrumentAt(pos)]++
			yCounts[pos.Y()]++
		}

		b.mu.Lock()
		eyePos := b.pos
		maxReach := float32(5.5)
		if b.gameMode == 1 || b.gameMode == 4 {
			maxReach = 7.0
		}
		b.mu.Unlock()

		bx := int32(math.Floor(float64(eyePos.X())))
		bz := int32(math.Floor(float64(eyePos.Z())))
		floorY := int32(math.Floor(float64(eyePos.Y()) - 1.62))
		bestYCount := 0
		for y, c := range yCounts {
			if c > bestYCount {
				bestYCount = c
				floorY = y
			}
		}

		needByInst := make(map[int]int)
		if isSong {
			for _, n := range song.UsedNotes {
				if n.Inst >= 0 && n.Inst <= 15 {
					needByInst[n.Inst]++
				}
			}
			var instList []int
			for inst, need := range needByInst {
				if have := haveByInst[inst]; have < need {
					instList = append(instList, inst)
				}
			}
			sort.Ints(instList)
			for _, inst := range instList {
				reqs = append(reqs, buildReq{inst: inst, count: needByInst[inst] - haveByInst[inst]})
			}
		}

		if len(reqs) == 0 {
			b.reply(fmt.Sprintf("[NoteFloor] Build (%s): all required instruments already exist.", label))
			return
		}

		// Collect candidate spots at floorY within reach, preferring empty air spots,
		// then surplus existing noteblocks whose instrument exceeds what the song needs.
		type candSpot struct {
			pos  protocol.BlockPos
			dist float32
		}
		var airSpots, surplusSpots []candSpot
		for dx := int32(-6); dx <= 6; dx++ {
			for dz := int32(-6); dz <= 6; dz++ {
				x := bx + dx
				z := bz + dz
				if x == bx && z == bz {
					continue
				}
				pos := protocol.BlockPos{x, floorY, z}
				center := mgl32.Vec3{float32(x) + 0.5, float32(floorY) + 0.5, float32(z) + 0.5}
				diff := center.Sub(eyePos)
				dist := float32(math.Sqrt(float64(diff.Dot(diff))))
				if dist > maxReach {
					continue
				}
				name, known := b.blockNameAt(pos)
				if known && (name == "" || name == "air") {
					airSpots = append(airSpots, candSpot{pos: pos, dist: dist})
				} else if existingMap[pos] && isSong {
					inst := b.noteBlockInstrumentAt(pos)
					if haveByInst[inst] > needByInst[inst] {
						surplusSpots = append(surplusSpots, candSpot{pos: pos, dist: dist})
					}
				}
			}
		}
		sort.Slice(airSpots, func(i, j int) bool { return airSpots[i].dist < airSpots[j].dist })
		sort.Slice(surplusSpots, func(i, j int) bool { return surplusSpots[i].dist < surplusSpots[j].dist })

		// Also include any surplus noteblocks in `existing` on other Y levels if needed.
		seenSpot := make(map[protocol.BlockPos]bool, len(airSpots)+len(surplusSpots))
		for _, s := range airSpots {
			seenSpot[s.pos] = true
		}
		for _, s := range surplusSpots {
			seenSpot[s.pos] = true
		}
		var extraSurplus []candSpot
		for _, pos := range existing {
			if seenSpot[pos] || !isSong {
				continue
			}
			inst := b.noteBlockInstrumentAt(pos)
			if haveByInst[inst] > needByInst[inst] {
				center := mgl32.Vec3{float32(pos.X()) + 0.5, float32(pos.Y()) + 0.5, float32(pos.Z()) + 0.5}
				diff := center.Sub(eyePos)
				dist := float32(math.Sqrt(float64(diff.Dot(diff))))
				extraSurplus = append(extraSurplus, candSpot{pos: pos, dist: dist})
			}
		}
		sort.Slice(extraSurplus, func(i, j int) bool { return extraSurplus[i].dist < extraSurplus[j].dist })

		spots := append(airSpots, surplusSpots...)
		spots = append(spots, extraSurplus...)
		spotIdx := 0
		built := 0
		totalReq := 0
		for _, r := range reqs {
			totalReq += r.count
		}

		b.mu.Lock()
		prevSneaking := b.sneaking
		b.sneaking = true
		b.mu.Unlock()
		defer func() {
			b.mu.Lock()
			b.sneaking = prevSneaking
			b.mu.Unlock()
		}()
		time.Sleep(60 * time.Millisecond)

		b.reply(fmt.Sprintf("[NoteFloor] Building %d note block(s) for %s at Y=%d...", totalReq, label, floorY))

		for _, req := range reqs {
			for c := 0; c < req.count; c++ {
				if ctx.Err() != nil {
					return
				}
				var chosen protocol.BlockPos
				found := false
				for spotIdx < len(spots) {
					cand := spots[spotIdx]
					spotIdx++
					if existingMap[cand.pos] && isSong {
						curInst := b.noteBlockInstrumentAt(cand.pos)
						if haveByInst[curInst] <= needByInst[curInst] {
							continue
						}
						haveByInst[curInst]--
					}
					chosen = cand.pos
					found = true
					break
				}
				if !found {
					b.reply(fmt.Sprintf("[NoteFloor] Build stopped after %d/%d block(s): no more reachable floor spots at Y=%d.",
						built, totalReq, floorY))
					return
				}
				if err := b.buildNoteBlockSpot(ctx, chosen, req.inst); err != nil {
					b.reply(fmt.Sprintf("[NoteFloor] Build stopped after %d/%d block(s): %v", built, totalReq, err))
					return
				}
				existingMap[chosen] = true
				haveByInst[req.inst]++
				built++
			}
		}

		if refreshed, err := b.scanNoteFloorBlocks(5); err == nil {
			b.mu.Lock()
			b.noteFloorBlocks = refreshed
			b.noteFloorMap = nil
			b.noteFloorMultiMap = nil
			b.mu.Unlock()
		}
		b.reply(fmt.Sprintf("[NoteFloor] Built %d/%d note block(s) for %s.", built, totalReq, label))
	}()
}

// noteFloorCmd handles:
//
//	notefloor scan [radius]
//	notefloor set <x1 y1 z1> <x2 y2 z2>
//	notefloor mode <mono|multiple>
//	notefloor analyse <path> [scan]
//	notefloor build <path | inst count>
//	notefloor tune <path> [mono|multiple] [unsafe]
//	notefloor play <path> [mono|multiple] [unsafe] [tps] [loop]
//	notefloor status
//	notefloor stop
func (b *Bot) noteFloorCmd(args []string) {
	if len(args) == 0 {
		b.reply("Usage: notefloor <scan|set|mode|analyse|tune|play|status|stop> ...")
		return
	}

	sub := strings.ToLower(args[0])
	switch sub {
	case "stop", "cancel":
		if b.stopNoteFloor() {
			b.reply("[NoteFloor] Stopped.")
		} else {
			b.reply("[NoteFloor] Not running.")
		}
	case "mode":
		if len(args) < 2 {
			b.mu.Lock()
			m := b.noteFloorMode
			cfg := b.cfg
			b.mu.Unlock()
			if m == "" {
				m = config.NoteFloorMode(cfg)
			}
			b.reply(fmt.Sprintf("[NoteFloor] Mode: %s (use 'notefloor mode <mono|multiple>').", m))
			return
		}
		m := strings.ToLower(strings.TrimSpace(args[1]))
		if m == "multi" {
			m = "multiple"
		}
		if m != "mono" && m != "multiple" {
			b.reply("Usage: notefloor mode <mono|multiple>")
			return
		}
		b.mu.Lock()
		b.noteFloorMode = m
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[NoteFloor] Mode set to %s.", m))
	case "status":
		b.mu.Lock()
		nBlocks := len(b.noteFloorBlocks)
		nMap := len(b.noteFloorMap)
		nMulti := len(b.noteFloorMultiMap)
		mode := b.noteFloorMode
		cfg := b.cfg
		active := b.noteFloorCancel != nil
		b.mu.Unlock()
		if mode == "" {
			mode = config.NoteFloorMode(cfg)
		}
		b.reply(fmt.Sprintf("[NoteFloor] mode=%s blocks=%d tuned_mono=%d tuned_multi=%d active=%v",
			mode, nBlocks, nMap, nMulti, active))
	case "scan":
		radius := 5
		if len(args) >= 2 {
			if r, err := strconv.Atoi(args[1]); err == nil && r > 0 {
				radius = r
			}
		}
		blocks, err := b.scanNoteFloorBlocks(radius)
		if err != nil {
			b.reply("[NoteFloor] Scan failed: " + err.Error())
			return
		}
		b.mu.Lock()
		b.noteFloorBlocks = blocks
		b.noteFloorMap = nil
		b.noteFloorMultiMap = nil
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[NoteFloor] Found %d note block(s) within reach.", len(blocks)))
	case "set":
		if len(args) < 7 {
			b.reply("Usage: notefloor set <x1 y1 z1> <x2 y2 z2>")
			return
		}
		nums := make([]int32, 6)
		for i := 0; i < 6; i++ {
			v, err := strconv.Atoi(args[i+1])
			if err != nil {
				b.reply("Usage: notefloor set <x1 y1 z1> <x2 y2 z2>")
				return
			}
			nums[i] = int32(v)
		}
		minX, maxX := nums[0], nums[3]
		if minX > maxX {
			minX, maxX = maxX, minX
		}
		minY, maxY := nums[1], nums[4]
		if minY > maxY {
			minY, maxY = maxY, minY
		}
		minZ, maxZ := nums[2], nums[5]
		if minZ > maxZ {
			minZ, maxZ = maxZ, minZ
		}
		b.mu.Lock()
		cc := b.chunkCache
		reg := b.blockRegistry
		b.mu.Unlock()
		filterNB := cc != nil && cc.IsEnabled() && reg != nil && reg.IsLoaded()
		var blocks []protocol.BlockPos
		for y := minY; y <= maxY; y++ {
			for x := minX; x <= maxX; x++ {
				for z := minZ; z <= maxZ; z++ {
					pos := protocol.BlockPos{x, y, z}
					if filterNB {
						if rid, ok := cc.BlockAt(pos); ok {
							if name, ok2 := reg.ResolveName(rid); ok2 {
								clean := strings.TrimPrefix(strings.ToLower(name), "minecraft:")
								if clean != "noteblock" && clean != "note_block" {
									continue
								}
							}
						}
					}
					blocks = append(blocks, pos)
				}
			}
		}
		b.mu.Lock()
		b.noteFloorBlocks = blocks
		b.noteFloorMap = nil
		b.noteFloorMultiMap = nil
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[NoteFloor] Registered %d note block(s).", len(blocks)))
	case "list":
		dir := "song"
		if len(args) >= 2 {
			dir = strings.Trim(strings.Join(args[1:], " "), "\"'")
			if dir == "" {
				dir = "song"
			}
		}
		files, err := b.listNoteFloorSongs(dir)
		if err != nil {
			b.reply("[NoteFloor] List failed: " + err.Error())
			return
		}
		if len(files) == 0 {
			b.reply(fmt.Sprintf("[NoteFloor] No .nbs or .json files found in %q.", dir))
			return
		}
		var items []string
		for i, f := range files {
			items = append(items, fmt.Sprintf("%d: %s", i+1, filepath.Base(f)))
		}
		b.reply(fmt.Sprintf("[NoteFloor] %s (%d): %s", dir, len(files), strings.Join(items, " | ")))
	case "ff", "fastforward", "fast-forward", "seek", "skip":
		if len(args) < 2 {
			b.reply("Usage: notefloor ff <seconds|duration> (e.g. 15 or 30s or -10s)")
			return
		}
		raw := strings.TrimSpace(args[1])
		var d time.Duration
		if parsed, err := time.ParseDuration(raw); err == nil {
			d = parsed
		} else if secs, err := strconv.ParseFloat(raw, 64); err == nil {
			d = time.Duration(secs * float64(time.Second))
		} else {
			b.reply("Usage: notefloor ff <seconds|duration> (e.g. 15 or 30s or -10s)")
			return
		}
		b.mu.Lock()
		ch := b.noteFloorSeekCh
		active := b.noteFloorCancel != nil
		b.mu.Unlock()
		if !active || ch == nil {
			b.reply("[NoteFloor] Not playing.")
			return
		}
		select {
		case ch <- d:
			b.reply(fmt.Sprintf("[NoteFloor] Seeked %v.", d))
		default:
			b.reply("[NoteFloor] Seek busy, try again.")
		}
	case "analyse", "analyze":
		if len(args) < 2 {
			b.reply("Usage: notefloor analyse <path | dir num> [scan]")
			return
		}
		doScan := false
		pathArgs := args[1:]
		if len(pathArgs) >= 2 && strings.ToLower(strings.TrimSpace(pathArgs[len(pathArgs)-1])) == "scan" {
			doScan = true
			pathArgs = pathArgs[:len(pathArgs)-1]
		}
		songPath, _, resolved, err := b.resolveNoteFloorSongArgs(pathArgs)
		if err != nil {
			b.reply("[NoteFloor] " + err.Error())
			return
		}
		if !resolved {
			songPath = strings.Trim(strings.Join(pathArgs, " "), "\"'")
		}
		if songPath == "" {
			b.reply("Usage: notefloor analyse <path | dir num> [scan]")
			return
		}
		b.analyseNoteFloorSong(songPath, doScan)
	case "build", "create", "setup":
		if len(args) < 2 {
			b.reply("Usage: notefloor build <path | dir num | inst count>")
			return
		}
		songPath, rest, resolved, err := b.resolveNoteFloorSongArgs(args[1:])
		if err != nil {
			b.reply("[NoteFloor] " + err.Error())
			return
		}
		if resolved {
			b.startNoteFloorBuild(append([]string{songPath}, rest...))
			return
		}
		b.startNoteFloorBuild(args[1:])
	case "tune", "play":
		if len(args) < 2 {
			b.reply(fmt.Sprintf("Usage: notefloor %s <path | dir num> [mono|multiple] [unsafe] [tps] [loop]", sub))
			return
		}
		b.mu.Lock()
		mode := b.noteFloorMode
		cfg := b.cfg
		b.mu.Unlock()
		if mode == "" {
			mode = config.NoteFloorMode(cfg)
		}
		unsafe := false
		loop := false
		var speedTPS float64
		resolvedPath, remainingArgs, resolved, err := b.resolveNoteFloorSongArgs(args[1:])
		if err != nil {
			b.reply("[NoteFloor] " + err.Error())
			return
		}
		var pathParts []string
		if resolved {
			pathParts = []string{resolvedPath}
		} else {
			remainingArgs = args[1:]
		}
		for _, a := range remainingArgs {
			al := strings.ToLower(strings.TrimSpace(a))
			switch al {
			case "mono":
				mode = "mono"
			case "multiple", "multi":
				mode = "multiple"
			case "unsafe", "fast", "true":
				unsafe = true
			case "safe", "false":
				unsafe = false
			case "loop", "repeat":
				loop = true
			default:
				if len(pathParts) > 0 {
					trimmed := strings.TrimSuffix(al, "tps")
					if v, err := strconv.ParseFloat(trimmed, 64); err == nil && v > 0 {
						speedTPS = v
						continue
					}
				}
				pathParts = append(pathParts, a)
			}
		}
		songPath := strings.Trim(strings.Join(pathParts, " "), "\"'")
		if songPath == "" {
			b.reply(fmt.Sprintf("Usage: notefloor %s <path> [mono|multiple] [unsafe] [tps]", sub))
			return
		}
		song, err := loadNoteFloorSong(songPath)
		if err != nil {
			b.reply("[NoteFloor] Failed to load song: " + err.Error())
			return
		}
		if len(song.Events) == 0 {
			b.reply("[NoteFloor] Song has no note events.")
			return
		}
		tickDur := time.Duration(song.TickMs) * time.Millisecond
		if speedTPS > 0 {
			if speedTPS < 0.25 {
				speedTPS = 0.25
			}
			song.TempoTPS = speedTPS
			tickDur = time.Duration(math.Round(float64(time.Second) / speedTPS))
		}

		b.stopNoteFloor()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		seekCh := make(chan time.Duration, 4)
		b.mu.Lock()
		b.noteFloorGen++
		myGen := b.noteFloorGen
		b.noteFloorCancel = cancel
		b.noteFloorDone = done
		b.noteFloorSeekCh = seekCh
		b.mu.Unlock()

		go func() {
			defer func() {
				cancel()
				b.mu.Lock()
				if b.noteFloorGen == myGen {
					b.noteFloorCancel = nil
					b.noteFloorDone = nil
					b.noteFloorSeekCh = nil
				}
				b.mu.Unlock()
				close(done)
			}()

			if mode == "multiple" {
				b.reply(fmt.Sprintf("[NoteFloor] Tuning %d note(s) [multiple] for %q...", len(song.UsedNotes), song.Name))
				multiMap, skipped, err := b.tuneNoteFloorMultiple(ctx, song, unsafe)
				if err != nil {
					if ctx.Err() == nil {
						b.reply("[NoteFloor] Tune failed: " + err.Error())
					}
					return
				}
				if len(skipped) > 0 {
					var skipStrs []string
					for i, s := range skipped {
						if i >= 8 {
							skipStrs = append(skipStrs, fmt.Sprintf("+%d more", len(skipped)-i))
							break
						}
						skipStrs = append(skipStrs, fmt.Sprintf("%s(%d):n%d", noteInstrumentName(s.Inst), s.Inst, s.Pitch))
					}
					b.reply(fmt.Sprintf("[NoteFloor] Tuned %d/%d [multiple]; skipped %d missing block(s): %s",
						len(multiMap), len(song.UsedNotes), len(skipped), strings.Join(skipStrs, ", ")))
				} else {
					b.reply(fmt.Sprintf("[NoteFloor] Tuned %d/%d [multiple] for %q.", len(multiMap), len(song.UsedNotes), song.Name))
				}
				if sub == "tune" {
					return
				}
				loopNote := ""
				if loop {
					loopNote = ", loop"
				}
				b.reply(fmt.Sprintf("[NoteFloor] Playing %q [multiple] (%d events, %.2f TPS%s)...", song.Name, len(song.Events), song.TempoTPS, loopNote))
				playNoteFloorEvents(ctx, seekCh, song, tickDur, loop, func(ev noteFloorEvent) {
					for _, n := range ev.Notes {
						if pos, ok := multiMap[noteKey(n.Inst, n.Pitch)]; ok {
							b.queueNoteBlockLeftClick(pos, 1)
						}
					}
				})
				if ctx.Err() == nil {
					b.reply(fmt.Sprintf("[NoteFloor] Finished playing %q.", song.Name))
				}
				return
			}

			b.reply(fmt.Sprintf("[NoteFloor] Tuning %d unique pitch(es) [mono] for %q...", len(song.UsedPitches), song.Name))
			pitchMap, skipped, err := b.tuneNoteFloorMono(ctx, song, unsafe)
			if err != nil {
				if ctx.Err() == nil {
					b.reply("[NoteFloor] Tune failed: " + err.Error())
				}
				return
			}
			if len(skipped) > 0 {
				b.reply(fmt.Sprintf("[NoteFloor] Tuned %d/%d [mono]; skipped %d pitch(es) (not enough blocks).",
					len(pitchMap), len(song.UsedPitches), len(skipped)))
			} else if sub == "tune" {
				b.reply(fmt.Sprintf("[NoteFloor] Tuned %d pitch(es) [mono] for %q.", len(pitchMap), song.Name))
			}
			if sub == "tune" {
				return
			}

			loopNote := ""
			if loop {
				loopNote = ", loop"
			}
			b.reply(fmt.Sprintf("[NoteFloor] Playing %q [mono] (%d events, %.2f TPS%s)...", song.Name, len(song.Events), song.TempoTPS, loopNote))
			playNoteFloorEvents(ctx, seekCh, song, tickDur, loop, func(ev noteFloorEvent) {
				for _, p := range ev.Pitches {
					if pos, ok := pitchMap[p]; ok {
						b.queueNoteBlockLeftClick(pos, 1)
					}
				}
			})
			if ctx.Err() == nil {
				b.reply(fmt.Sprintf("[NoteFloor] Finished playing %q.", song.Name))
			}
		}()
	default:
		b.reply("Usage: notefloor <scan|set|mode|list|analyse|build|tune|play|ff|status|stop> ...")
	}
}

func (b *Bot) listNoteFloorSongs(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext == ".nbs" || ext == ".json" {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(files)
	b.mu.Lock()
	b.noteFloorList = append([]string(nil), files...)
	b.mu.Unlock()
	return files, nil
}

// resolveNoteFloorSongArgs resolves `<dir> <1-based-number>` or `<1-based-number>`
// (from the last `notefloor list`) into a concrete file path and remaining flags.
func (b *Bot) resolveNoteFloorSongArgs(args []string) (string, []string, bool, error) {
	if len(args) == 0 {
		return "", nil, false, nil
	}
	first := strings.Trim(args[0], "\"'")
	if len(args) >= 2 {
		if idx, err := strconv.Atoi(strings.TrimSpace(args[1])); err == nil && idx >= 1 {
			if info, statErr := os.Stat(first); statErr == nil && info.IsDir() {
				files, listErr := b.listNoteFloorSongs(first)
				if listErr != nil {
					return "", nil, false, listErr
				}
				if idx > len(files) {
					return "", nil, false, fmt.Errorf("index %d out of range (1..%d in %q)", idx, len(files), first)
				}
				return files[idx-1], args[2:], true, nil
			}
		}
	}
	if idx, err := strconv.Atoi(strings.TrimSpace(first)); err == nil && idx >= 1 {
		b.mu.Lock()
		cached := append([]string(nil), b.noteFloorList...)
		b.mu.Unlock()
		if len(cached) > 0 {
			if idx > len(cached) {
				return "", nil, false, fmt.Errorf("index %d out of range (1..%d from last list)", idx, len(cached))
			}
			return cached[idx-1], args[1:], true, nil
		}
	}
	return "", args, false, nil
}

func playNoteFloorEvents(ctx context.Context, seekCh <-chan time.Duration, song noteFloorSong, tickDur time.Duration, loop bool, fireFn func(ev noteFloorEvent)) {
	for {
		startTime := time.Now()
		i := 0
		for i < len(song.Events) {
			if ctx.Err() != nil {
				return
			}
			ev := song.Events[i]
			targetTime := startTime.Add(time.Duration(ev.Tick) * tickDur)
			if wait := time.Until(targetTime); wait > 0 {
				select {
				case <-ctx.Done():
					return
				case delta := <-seekCh:
					startTime = startTime.Add(-delta)
					if delta < 0 {
						now := time.Now()
						j := 0
						for j < len(song.Events) && startTime.Add(time.Duration(song.Events[j].Tick)*tickDur).Before(now) {
							j++
						}
						i = j
						continue
					}
					now := time.Now()
					for i < len(song.Events) && !startTime.Add(time.Duration(song.Events[i].Tick)*tickDur).After(now) {
						i++
					}
					continue
				case <-time.After(wait):
				}
			}
			select {
			case delta := <-seekCh:
				startTime = startTime.Add(-delta)
				now := time.Now()
				if delta < 0 {
					j := 0
					for j < len(song.Events) && startTime.Add(time.Duration(song.Events[j].Tick)*tickDur).Before(now) {
						j++
					}
					i = j
					continue
				}
				for i < len(song.Events) && !startTime.Add(time.Duration(song.Events[i].Tick)*tickDur).After(now) {
					i++
				}
				continue
			default:
			}
			fireFn(ev)
			i++
		}
		if !loop {
			return
		}
		gap := tickDur
		if gap < 100*time.Millisecond {
			gap = 100 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(gap):
		}
	}
}
