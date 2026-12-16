package bot

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"bebot/src/config"
)

func (b *Bot) configCmd(args []string) {
	if len(args) == 0 {
		b.reply("Usage: cfg <key> [value] | cfg list | cfg save (e.g. 'cfg mining.timeout_sec 20')")
		return
	}
	if strings.EqualFold(args[0], "save") {
		b.mu.Lock()
		cfgCopy := b.cfg
		cfgPath := b.configPath
		b.mu.Unlock()
		if cfgPath == "" {
			b.reply("[Config] No config file path configured.")
			return
		}
		if err := config.SaveConfig(cfgPath, cfgCopy); err != nil {
			b.reply(fmt.Sprintf("[Config] Failed to save %s: %v", cfgPath, err))
			return
		}
		b.reply(fmt.Sprintf("[Config] Saved to %s.", cfgPath))
		return
	}
	if strings.EqualFold(args[0], "list") {
		b.mu.Lock()
		cfg := b.cfg
		b.mu.Unlock()
		var lines []string
		collectConfigKeys(reflect.ValueOf(cfg), "", &lines)
		b.reply(strings.Join(lines, "\n"))
		return
	}

	key := strings.TrimSpace(args[0])
	if len(args) == 1 {
		b.mu.Lock()
		cfg := b.cfg
		b.mu.Unlock()
		fv, err := lookupConfigField(reflect.ValueOf(&cfg).Elem(), key)
		if err != nil {
			b.reply(fmt.Sprintf("[Config] %v", err))
			return
		}
		b.reply(fmt.Sprintf("[Config] %s = %s", key, formatConfigValue(key, fv, cfg)))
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
		fv.SetString(raw)
	default:
		return fmt.Errorf("field type %s cannot be set directly", fv.Type())
	}
	return nil
}

func resetNumericDefault(key string, fv reflect.Value) error {
	norm := strings.ToLower(strings.ReplaceAll(key, "-", "_"))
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
		}
		fv.SetInt(def)
		return nil
	case reflect.Float32, reflect.Float64:
		var def float64
		switch norm {
		case "behaviour.walk_speed":
			def = 0.15
		case "mining.timeout_sec":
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
	case "debug.dump.packet.text":
		return config.DebugDumpPacketTextOn(cfg), true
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
		return fmt.Sprintf("%q", fv.String())
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(fv.Float(), 'f', -1, fv.Type().Bits())
	default:
		return fmt.Sprintf("%v", fv.Interface())
	}
}

func collectConfigKeys(v reflect.Value, prefix string, out *[]string) {
	if cfg, ok := v.Interface().(config.Config); ok {
		collectConfigKeysWithRoot(v, prefix, cfg, out)
		return
	}
}

func collectConfigKeysWithRoot(v reflect.Value, prefix string, cfg config.Config, out *[]string) {
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return
	}
	t := v.Type()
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
		fv := v.Field(i)
		if fv.Kind() == reflect.Struct {
			collectConfigKeysWithRoot(fv, fullKey, cfg, out)
			continue
		}
		*out = append(*out, fmt.Sprintf("%s = %s", fullKey, formatConfigValue(fullKey, fv, cfg)))
	}
}
