package bot

import (
	"bytes"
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
