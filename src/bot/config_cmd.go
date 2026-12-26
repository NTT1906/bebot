package bot

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"

	"bebot/src/config"

	"github.com/pelletier/go-toml"
)

func (b *Bot) configCmd(args []string) {
	if len(args) == 0 {
		b.reply("Usage: cfg <key> [value] | cfg list | cfg save (e.g. 'cfg behaviour.mining.timeout_sec 20')")
		return
	}
	if strings.EqualFold(args[0], "save") {
		b.mu.Lock()
		cfgCopy := b.cfg
		savedCopy := b.savedCfg
		cfgPath := b.configPath
		b.mu.Unlock()
		if cfgPath == "" {
			b.reply("[Config] No config file path configured.")
			return
		}
		if err := saveConfigDiff(cfgPath, savedCopy, cfgCopy); err != nil {
			b.reply(fmt.Sprintf("[Config] Failed to save %s: %v", cfgPath, err))
			return
		}
		b.mu.Lock()
		b.savedCfg = cfgCopy
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[Config] Saved to %s.", cfgPath))
		return
	}
	if strings.EqualFold(args[0], "list") {
		b.mu.Lock()
		cfg := b.cfg
		saved := b.savedCfg
		b.mu.Unlock()
		var lines []string
		collectConfigKeysWithDiff(reflect.ValueOf(cfg), reflect.ValueOf(saved), "", cfg, saved, &lines)
		b.reply(strings.Join(lines, "\n"))
		return
	}

	key := strings.TrimSpace(args[0])
	if len(args) == 1 {
		b.mu.Lock()
		cfg := b.cfg
		saved := b.savedCfg
		b.mu.Unlock()
		fv, err := lookupConfigField(reflect.ValueOf(&cfg).Elem(), key)
		if err != nil {
			b.reply(fmt.Sprintf("[Config] %v", err))
			return
		}
		sfv, _ := lookupConfigField(reflect.ValueOf(&saved).Elem(), key)
		valStr := formatConfigValue(key, fv, cfg)
		if sfv.IsValid() && valStr != formatConfigValue(key, sfv, saved) {
			valStr += " *"
		}
		b.reply(fmt.Sprintf("[Config] %s = %s", key, valStr))
		return
	}

	if strings.EqualFold(key, "version") {
		b.reply("[Config] 'version' is read-only.")
		return
	}

	rawVal := strings.Join(args[1:], " ")
	b.mu.Lock()
	cfgCopy := b.cfg
	fv, err := lookupConfigField(reflect.ValueOf(&cfgCopy).Elem(), key)
	if err != nil {
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[Config] %v", err))
		return
	}
	if err := setConfigField(key, fv, rawVal); err != nil {
		b.mu.Unlock()
		b.reply(fmt.Sprintf("[Config] invalid value for %s: %v", key, err))
		return
	}
	b.cfg = cfgCopy
	pathOpts := pathSearchOptionsFromConfig(cfgCopy)
	b.pathOptions = &pathOpts
	debugDumpPacketText.Store(config.DebugDumpPacketTextOn(cfgCopy))
	b.mu.Unlock()

	b.reply(fmt.Sprintf("[Config] %s = %s", key, formatConfigValue(key, fv, cfgCopy)))
}

// saveConfigDiff merges only keys that changed between prev and cur into the
// existing config file on disk, preserving existing keys and avoiding writing
// unrelated unset defaults.
func saveConfigDiff(path string, prev, cur config.Config) error {
	isTOML := strings.HasSuffix(strings.ToLower(path), ".toml")
	root := make(map[string]any)
	if data, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(data))) > 0 {
		if isTOML {
			if tree, terr := toml.LoadBytes(data); terr == nil {
				root = tree.ToMap()
			}
		} else {
			_ = json.Unmarshal(data, &root)
		}
	}
	if _, ok := root["version"]; !ok {
		v := cur.Version
		if v <= 0 {
			v = config.CurrentConfigVersion
		}
		root["version"] = v
	}
	applyStructDiff(reflect.ValueOf(prev), reflect.ValueOf(cur), root, isTOML)

	if isTOML {
		out, err := toml.Marshal(root)
		if err != nil {
			return err
		}
		return os.WriteFile(path, out, 0644)
	}
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, out, 0644)
}

func applyStructDiff(prev, cur reflect.Value, dst map[string]any, isTOML bool) {
	t := cur.Type()
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		jn, tn := configFieldNames(sf)
		if jn == "" || jn == "-" {
			continue
		}
		key := jn
		if isTOML && tn != "" {
			key = tn
		}
		pf := prev.Field(i)
		cf := cur.Field(i)
		if cf.Kind() == reflect.Struct {
			sub, _ := dst[key].(map[string]any)
			if sub == nil {
				sub = make(map[string]any)
			}
			applyStructDiff(pf, cf, sub, isTOML)
			if len(sub) > 0 {
				dst[key] = sub
			} else {
				delete(dst, key)
			}
			continue
		}
		if reflect.DeepEqual(pf.Interface(), cf.Interface()) {
			continue
		}
		if cf.Kind() == reflect.Pointer {
			if cf.IsNil() {
				delete(dst, key)
			} else {
				dst[key] = cf.Elem().Interface()
			}
			continue
		}
		dst[key] = cf.Interface()
	}
}

func configFieldNames(sf reflect.StructField) (jsonName, tomlName string) {
	if tag := sf.Tag.Get("json"); tag != "" {
		jsonName = strings.Split(tag, ",")[0]
	}
	if tag := sf.Tag.Get("toml"); tag != "" {
		tomlName = strings.Split(tag, ",")[0]
	}
	return jsonName, tomlName
}

func lookupConfigField(v reflect.Value, dottedKey string) (reflect.Value, error) {
	parts := strings.Split(dottedKey, ".")
	cur := v
	for _, part := range parts {
		if strings.EqualFold(part, "behavior") {
			part = "behaviour"
		}
		for cur.Kind() == reflect.Pointer {
			if cur.IsNil() {
				cur.Set(reflect.New(cur.Type().Elem()))
			}
			cur = cur.Elem()
		}
		if cur.Kind() != reflect.Struct {
			return reflect.Value{}, fmt.Errorf("unknown key %q", dottedKey)
		}
		t := cur.Type()
		found := false
		for i := 0; i < t.NumField(); i++ {
			sf := t.Field(i)
			jn, tn := configFieldNames(sf)
			if jn == "-" {
				continue
			}
			if strings.EqualFold(part, jn) || (tn != "" && strings.EqualFold(part, tn)) || strings.EqualFold(part, sf.Name) {
				cur = cur.Field(i)
				found = true
				break
			}
		}
		if !found {
			return reflect.Value{}, fmt.Errorf("unknown key %q", dottedKey)
		}
	}
	return cur, nil
}

func setConfigField(key string, fv reflect.Value, raw string) error {
	if fv.Kind() != reflect.String && config.IsDefaultKeyword(raw) {
		if fv.Kind() == reflect.Pointer {
			fv.Set(reflect.Zero(fv.Type()))
			return nil
		}
		return resetNumericDefault(key, fv)
	}
	if fv.Kind() == reflect.Pointer && fv.Type().Elem().Kind() == reflect.Bool {
		b, err := strconv.ParseBool(strings.TrimSpace(raw))
		if err != nil {
			return err
		}
		ptr := reflect.New(fv.Type().Elem())
		ptr.Elem().SetBool(b)
		fv.Set(ptr)
		return nil
	}
	switch fv.Kind() {
	case reflect.Bool:
		b, err := strconv.ParseBool(strings.TrimSpace(raw))
		if err != nil {
			return err
		}
		fv.SetBool(b)
	case reflect.Int, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, fv.Type().Bits())
		if err != nil {
			return err
		}
		fv.SetInt(n)
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(strings.TrimSpace(raw), fv.Type().Bits())
		if err != nil {
			return err
		}
		fv.SetFloat(f)
	case reflect.String:
		normKey := strings.ToLower(strings.ReplaceAll(key, "-", "_"))
		normKey = strings.ReplaceAll(normKey, "behavior.", "behaviour.")
		if normKey == "behaviour.drop_item_mode" || normKey == "behaviour.equip_item_mode" {
			if config.IsDefaultKeyword(raw) {
				fv.SetString("")
				return nil
			}
			switch strings.ToLower(strings.TrimSpace(raw)) {
			case "item_stack", "itemstack", "stack":
				fv.SetString("item_stack")
				return nil
			case "legacy":
				fv.SetString("legacy")
				return nil
			default:
				return fmt.Errorf("expected item_stack, legacy, or ~, got %q", raw)
			}
		}
		fv.SetString(raw)
	default:
		return fmt.Errorf("field type %s cannot be set directly", fv.Type())
	}
	return nil
}

func resetNumericDefault(key string, fv reflect.Value) error {
	norm := strings.ToLower(strings.ReplaceAll(key, "-", "_"))
	norm = strings.ReplaceAll(norm, "behavior.", "behaviour.")
	w := config.DefaultPathfindingWeights()
	switch fv.Kind() {
	case reflect.Int, reflect.Int32, reflect.Int64:
		var def int64
		switch norm {
		case "behaviour.render_distance":
			def = config.DefaultRenderDistance
		case "behaviour.server_stall_threshold_ms":
			def = config.DefaultServerStallThresholdMs
		case "behaviour.nearest_player_scan_ticks":
			def = config.DefaultNearestPlayerScanTicks
		case "behaviour.reconnect_base_delay_ms":
			def = 5000
		case "behaviour.rules.durability_guard_threshold":
			def = config.DefaultDurabilityGuardThreshold
		case "behaviour.pathfinding.continue_retry_ms":
			def = config.DefaultPathfindingContinueRetryMs
		}
		fv.SetInt(def)
		return nil
	case reflect.Float32, reflect.Float64:
		var def float64
		switch norm {
		case "behaviour.walk_speed":
			def = 0.15
		case "behaviour.mining.timeout_sec":
			def = 3.0
		case "behaviour.pathfinding.weights.walk_cardinal":
			def = w.WalkCardinal
		case "behaviour.pathfinding.weights.walk_diagonal":
			def = w.WalkDiagonal
		case "behaviour.pathfinding.weights.step_up":
			def = w.StepUp
		case "behaviour.pathfinding.weights.drop_1":
			def = w.Drop1
		case "behaviour.pathfinding.weights.drop_2":
			def = w.Drop2
		case "behaviour.pathfinding.weights.drop_3":
			def = w.Drop3
		case "behaviour.pathfinding.weights.water_penalty":
			def = w.WaterPenalty
		case "behaviour.pathfinding.weights.climb_up":
			def = w.ClimbUp
		case "behaviour.pathfinding.weights.climb_down":
			def = w.ClimbDown
		case "behaviour.pathfinding.weights.gap_jump":
			def = w.GapJump
		case "behaviour.pathfinding.weights.vertical":
			def = w.Vertical
		}
		fv.SetFloat(def)
		return nil
	case reflect.Bool:
		fv.SetBool(false)
		return nil
	default:
		return fmt.Errorf("field type %s cannot be reset to default", fv.Type())
	}
}

func defaultBoolValue(key string, cfg config.Config) (bool, bool) {
	norm := strings.ToLower(strings.ReplaceAll(key, "-", "_"))
	norm = strings.ReplaceAll(norm, "behavior.", "behaviour.")
	switch norm {
	case "commands_via_chat":
		return false, true
	case "free_mem_after_join":
		return config.FreeMemAfterJoinOn(cfg), true
	case "log_to_file":
		return config.LogToFileOn(cfg), true
	case "skin.override_appearance":
		return config.OverrideAppearanceOn(cfg.Skin), true
	case "behaviour.dedup_bot_reply":
		return config.DedupBotReplyOn(cfg), true
	case "behaviour.palette_load":
		return config.PaletteLoadOn(cfg), true
	case "behaviour.chunk_load":
		return config.ChunkLoadOn(cfg), true
	case "behaviour.pathfinding.auto_load":
		return config.PathfindingAutoLoadOn(cfg), true
	case "behaviour.pathfinding.allow_diagonals":
		return config.PathfindingAllowDiagonalsOn(cfg), true
	case "behaviour.pathfinding.allow_drops":
		return config.PathfindingAllowDropsOn(cfg), true
	case "behaviour.pathfinding.allow_gap_jumps":
		return config.PathfindingAllowGapJumpsOn(cfg), true
	case "behaviour.pathfinding.silent_logs":
		return config.PathfindingSilentLogsOn(cfg), true
	case "behaviour.rules.auto_eat":
		return config.RuleAutoEatOn(cfg), true
	case "behaviour.rules.auto_respawn":
		return config.RuleAutoRespawnOn(cfg), true
	case "behaviour.rules.auto_death_back":
		return config.RuleAutoDeathBackOn(cfg), true
	case "behaviour.rules.auto_totem":
		return config.RuleAutoTotemOn(cfg), true
	case "behaviour.rules.auto_armor":
		return config.RuleAutoArmorOn(cfg), true
	case "behaviour.rules.auto_doors":
		return config.RuleAutoDoorsOn(cfg), true
	case "behaviour.rules.auto_scaffold":
		return config.RuleAutoScaffoldOn(cfg), true
	case "behaviour.rules.auto_tool":
		return config.RuleAutoToolOn(cfg), true
	case "behaviour.rules.durability_guard":
		return config.RuleDurabilityGuardOn(cfg), true
	case "debug.dump.packet.text":
		return config.DebugDumpPacketTextOn(cfg), true
	case "debug.dump.packet.sub_chunk_request":
		return config.DebugDumpPacketSubChunkRequestOn(cfg), true
	case "debug.dump.packet.player_location":
		return config.DebugDumpPacketPlayerLocationOn(cfg), true
	case "debug.dump.packet.locator_bar":
		return config.DebugDumpPacketLocatorBarOn(cfg), true
	case "debug.dump.packet.block_event":
		return config.DebugDumpPacketBlockEventOn(cfg), true
	case "debug.dump.packet.inventory":
		return config.DebugDumpPacketInventoryOn(cfg), true
	default:
		return false, false
	}
}

func formatConfigValue(key string, fv reflect.Value, cfg config.Config) string {
	if fv.Kind() == reflect.Pointer {
		if fv.IsNil() {
			if def, ok := defaultBoolValue(key, cfg); ok {
				return fmt.Sprintf("<default: %v>", def)
			}
			return "<default>"
		}
		fv = fv.Elem()
	}
	switch fv.Kind() {
	case reflect.String:
		normKey := strings.ToLower(strings.ReplaceAll(key, "-", "_"))
		normKey = strings.ReplaceAll(normKey, "behavior.", "behaviour.")
		if normKey == "behaviour.drop_item_mode" && fv.String() == "" {
			return fmt.Sprintf("<default: %q>", config.DefaultDropItemMode)
		}
		if normKey == "behaviour.equip_item_mode" && fv.String() == "" {
			return fmt.Sprintf("<default: %q>", config.DefaultEquipItemMode)
		}
		return fmt.Sprintf("%q", fv.String())
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(fv.Float(), 'f', -1, fv.Type().Bits())
	default:
		return fmt.Sprintf("%v", fv.Interface())
	}
}

func collectConfigKeysWithDiff(curV, savedV reflect.Value, prefix string, curCfg, savedCfg config.Config, out *[]string) {
	if curV.Kind() == reflect.Pointer {
		if curV.IsNil() {
			return
		}
		curV = curV.Elem()
	}
	if savedV.Kind() == reflect.Pointer && !savedV.IsNil() {
		savedV = savedV.Elem()
	}
	if curV.Kind() != reflect.Struct {
		return
	}
	t := curV.Type()
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		jn, _ := configFieldNames(sf)
		if jn == "" || jn == "-" {
			continue
		}
		fullKey := jn
		if prefix != "" {
			fullKey = prefix + "." + jn
		}
		cf := curV.Field(i)
		var pf reflect.Value
		if savedV.IsValid() && savedV.Kind() == reflect.Struct {
			pf = savedV.Field(i)
		}
		if cf.Kind() == reflect.Struct {
			collectConfigKeysWithDiff(cf, pf, fullKey, curCfg, savedCfg, out)
			continue
		}
		curStr := formatConfigValue(fullKey, cf, curCfg)
		if pf.IsValid() && curStr != formatConfigValue(fullKey, pf, savedCfg) {
			curStr += " *"
		}
		*out = append(*out, fmt.Sprintf("%s = %s", fullKey, curStr))
	}
}
