package notefloor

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

// Note represents a single instrument + pitch (0..24) in a song.
type Note struct {
	Inst  int `json:"inst"`
	Pitch int `json:"pitch"`
}

// Event represents all notes triggered on a given song tick.
type Event struct {
	Tick    int    `json:"tick"`
	Pitches []int  `json:"pitches"`
	Notes   []Note `json:"notes,omitempty"`
}

// Song holds parsed .nbs or .json noteblock song data.
type Song struct {
	Name        string  `json:"name"`
	Author      string  `json:"author"`
	TempoTPS    float64 `json:"tempo_tps"`
	TickMs      int     `json:"tick_ms"`
	UsedPitches []int   `json:"used_pitches"`
	UsedNotes   []Note  `json:"used_notes,omitempty"`
	Events      []Event `json:"events"`
}

// NoteKey packs an instrument ID and pitch into a uint32 map key.
func NoteKey(inst, pitch int) uint32 {
	return (uint32(inst&0xffff) << 16) | uint32(pitch&0xffff)
}

var nbsInstrumentInfo = []struct {
	name       string
	underBlock string
}{
	{"harp", "any/dirt"},                      // 0: piano / harp (F#3-F#5)
	{"bass", "wood/planks"},                   // 1: string bass / double bass (F#1-F#3)
	{"basedrum", "stone"},                     // 2: bass drum / kick (~F#1-D#3)
	{"snare", "sand/gravel"},                  // 3: snare drum (~F3-F5)
	{"hat", "glass"},                          // 4: hi-hat / clicks & sticks (~A3-A5)
	{"guitar", "wool"},                        // 5: acoustic guitar / harpsichord (F#2-F#4)
	{"flute", "clay"},                         // 6: flute (F#4-F#6; BE also honeycomb/infested/resin)
	{"bell", "gold_block"},                    // 7: bell / glockenspiel (F#5-F#7)
	{"chime", "packed_ice"},                   // 8: chime / celesta (F#5-F#7)
	{"xylophone", "bone_block"},               // 9: xylophone (F#5-F#7)
	{"iron_xylophone", "iron_block"},          // 10: vibraphone / iron xylophone (F#3-F#5)
	{"cow_bell", "soul_sand"},                 // 11: cowbell (F#4-F#6)
	{"didgeridoo", "pumpkin"},                 // 12: didgeridoo (F#1-F#3)
	{"bit", "emerald_block"},                  // 13: square wave / synth / clarinet (F#3-F#5)
	{"banjo", "hay_block"},                    // 14: banjo (F#3-F#5)
	{"pling", "glowstone"},                    // 15: 60's electric piano / synth pling (F#3-F#5)
	{"trumpet", "copper_block"},               // 16: trumpet (F#3-F#5, unoxidized copper)
	{"trumpet_exposed", "exposed_copper"},     // 17: exposed trumpet / distorted trumpet / cornet (F#3-F#5)
	{"trumpet_weathered", "weathered_copper"}, // 18: weathered trumpet / trombone (F#2-F#4)
	{"trumpet_oxidized", "oxidized_copper"},   // 19: oxidized trumpet / distorted trombone / euphonium (F#2-F#4)
}

// MaxInstrumentID returns the highest supported built-in instrument ID.
func MaxInstrumentID() int {
	return len(nbsInstrumentInfo) - 1
}

// InstrumentName returns the human-readable name for a vanilla/custom instrument ID.
func InstrumentName(inst int) string {
	if inst >= 0 && inst < len(nbsInstrumentInfo) {
		return nbsInstrumentInfo[inst].name
	}
	return fmt.Sprintf("custom_%d", inst)
}

// InstrumentUnderBlock returns the block type required beneath a Note Block for inst.
func InstrumentUnderBlock(inst int) string {
	if inst >= 0 && inst < len(nbsInstrumentInfo) {
		return nbsInstrumentInfo[inst].underBlock
	}
	return "unknown"
}

// InstrumentFromUnderBlock maps the block directly beneath a noteblock
// to its NBS/Bedrock instrument ID (0..19).
func InstrumentFromUnderBlock(blockName string) int {
	b := strings.ToLower(strings.TrimPrefix(blockName, "minecraft:"))
	switch {
	case b == "", b == "air":
		return 0
	case b == "gold_block":
		return 7 // bell
	case b == "clay", b == "honeycomb_block", strings.HasPrefix(b, "infested_"), b == "resin_block":
		return 6 // flute
	case strings.Contains(b, "packed_ice"), b == "blue_ice", b == "brittle_ice", b == "icicle", b == "ice_crystal":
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
	case strings.Contains(b, "exposed_copper"):
		return 17 // trumpet_exposed
	case strings.Contains(b, "weathered_copper"):
		return 18 // trumpet_weathered
	case strings.Contains(b, "oxidized_copper"):
		return 19 // trumpet_oxidized
	case strings.Contains(b, "copper"):
		return 16 // trumpet
	default:
		return 0 // harp
	}
}

// ParseInstrumentArg parses a numeric ID (0..19), instrument name, or under-block alias.
func ParseInstrumentArg(raw string) (int, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	maxInst := MaxInstrumentID()
	if n, err := strconv.Atoi(s); err == nil {
		if n >= 0 && n <= maxInst {
			return n, true
		}
		return 0, false
	}
	for i := 0; i <= maxInst; i++ {
		if strings.EqualFold(InstrumentName(i), s) {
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
	case "copper", "copper_block", "waxed_copper", "waxed_copper_block":
		return 16, true
	case "exposed_copper", "waxed_exposed_copper":
		return 17, true
	case "weathered_copper", "waxed_weathered_copper":
		return 18, true
	case "oxidized_copper", "waxed_oxidized_copper":
		return 19, true
	}
	return 0, false
}

// IsGravityBlock reports whether cleanName is a gravity-affected block needing support underneath.
func IsGravityBlock(cleanName string) bool {
	b := strings.TrimPrefix(strings.ToLower(cleanName), "minecraft:")
	if b == "soul_sand" || b == "sandstone" || b == "red_sandstone" || strings.HasPrefix(b, "smooth_sandstone") || strings.HasPrefix(b, "chiseled_sandstone") || strings.HasPrefix(b, "cut_sandstone") {
		return false
	}
	return b == "sand" || b == "red_sand" || b == "gravel" || strings.Contains(b, "concrete_powder")
}

// LoadSong loads a .nbs or .json noteblock song from disk.
func LoadSong(path string) (Song, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Song{}, err
	}
	if strings.HasSuffix(strings.ToLower(strings.TrimSpace(path)), ".nbs") {
		return ParseNBSSong(data, path)
	}
	var song Song
	if err := json.Unmarshal(data, &song); err != nil {
		return Song{}, err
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
					ev.Notes = append(ev.Notes, Note{Inst: 0, Pitch: p})
				}
			}
			for _, n := range ev.Notes {
				k := NoteKey(n.Inst, n.Pitch)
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

// FoldNBSKeyToPitch wraps an NBS key (33..57 = F#3..F#5) into Minecraft's 0..24 pitch range.
func FoldNBSKeyToPitch(key int) int {
	p := key - 33
	for p < 0 {
		p += 12
	}
	for p > 24 {
		p -= 12
	}
	return p
}

// ParseNBSSong decodes an OpenNoteBlockStudio (.nbs) binary file into a Song,
// skipping silent (velocity == 0) notes and muted/zero-volume layers.
func ParseNBSSong(data []byte, path string) (Song, error) {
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
		return Song{}, err
	}
	var version uint8
	vanillaCount := uint8(16)
	var layerCount uint16
	if first == 0 {
		version, err = readU8()
		if err != nil {
			return Song{}, err
		}
		vanillaCount, err = readU8()
		if err != nil {
			return Song{}, err
		}
		if version >= 3 {
			if _, err := readU16(); err != nil {
				return Song{}, err
			}
		}
		layerCount, err = readU16()
		if err != nil {
			return Song{}, err
		}
	} else {
		layerCount, err = readU16()
		if err != nil {
			return Song{}, err
		}
	}

	name, err := readStr()
	if err != nil {
		return Song{}, err
	}
	author, err := readStr()
	if err != nil {
		return Song{}, err
	}
	if _, err := readStr(); err != nil {
		return Song{}, err
	}
	if _, err := readStr(); err != nil {
		return Song{}, err
	}
	tempoRaw, err := readU16()
	if err != nil {
		return Song{}, err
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
			return Song{}, err
		}
	}
	for i := 0; i < 5; i++ {
		if _, err := readI32(); err != nil {
			return Song{}, err
		}
	}
	if _, err := readStr(); err != nil {
		return Song{}, err
	}
	if version >= 4 {
		if _, err := readU8(); err != nil {
			return Song{}, err
		}
		if _, err := readU8(); err != nil {
			return Song{}, err
		}
		if _, err := readU16(); err != nil {
			return Song{}, err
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
			return Song{}, err
		}
		if tickJump == 0 {
			break
		}
		tick += int(tickJump)
		layer := -1

		for {
			layerJump, err := readU16()
			if err != nil {
				return Song{}, err
			}
			if layerJump == 0 {
				break
			}
			layer += int(layerJump)
			instU8, err := readU8()
			if err != nil {
				return Song{}, err
			}
			key, err := readU8()
			if err != nil {
				return Song{}, err
			}
			velocity := uint8(100)
			if version >= 4 {
				velocity, err = readU8()
				if err != nil {
					return Song{}, err
				}
				if _, err := readU8(); err != nil {
					return Song{}, err
				}
				if _, err := readI16(); err != nil {
					return Song{}, err
				}
			}
			if velocity == 0 {
				continue
			}

			inst := int(instU8)
			if maxVanilla := MaxInstrumentID(); inst >= int(vanillaCount) && inst <= maxVanilla {
				// Shift custom instruments from older NBS files (e.g. vanilla_cnt=16) past
				// built-in trumpet IDs (16..19) so custom .ogg sounds aren't mistaken for trumpets.
				inst = maxVanilla + 1 + (inst - int(vanillaCount))
			}

			rawNotes = append(rawNotes, rawNBSNote{
				tick:  tick,
				layer: layer,
				inst:  inst,
				pitch: FoldNBSKeyToPitch(int(key)),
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
	tickNotes := make(map[int][]Note)
	tickNoteSeen := make(map[int]map[uint32]bool)
	usedSet := make(map[int]bool)
	usedNoteSet := make(map[uint32]Note)

	for _, rn := range rawNotes {
		if rn.layer >= 0 && rn.layer < len(layers) {
			li := layers[rn.layer]
			if li.vol == 0 || li.lock == 1 || (hasSolo && li.lock != 2) {
				continue
			}
		}
		usedSet[rn.pitch] = true
		nk := NoteKey(rn.inst, rn.pitch)
		noteObj := Note{Inst: rn.inst, Pitch: rn.pitch}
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

	events := make([]Event, 0, len(ticks))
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
		events = append(events, Event{Tick: t, Pitches: ps, Notes: ns})
	}

	used := make([]int, 0, len(usedSet))
	for p := range usedSet {
		used = append(used, p)
	}
	sort.Ints(used)

	usedNotes := make([]Note, 0, len(usedNoteSet))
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

	return Song{
		Name:        name,
		Author:      author,
		TempoTPS:    tempoTPS,
		TickMs:      tickMs,
		UsedPitches: used,
		UsedNotes:   usedNotes,
		Events:      events,
	}, nil
}

// ListSongs returns sorted .nbs and .json file paths inside dir.
func ListSongs(dir string) ([]string, error) {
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
	return files, nil
}
