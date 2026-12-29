package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	bauth "bebot/src/auth"
	"bebot/src/bot"
	"bebot/src/config"
	"bebot/src/logger"

	"github.com/google/uuid"
	mauth "github.com/sandertv/gophertunnel/minecraft/auth"
	"golang.org/x/oauth2"
)

func isFlagPassed(name string) bool {
	found := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

func main() {
	log.SetFlags(log.Ltime)
	log.SetOutput(logger.NewFormatWriter(os.Stderr))

	configPath := flag.String("config", "config.json", "bot configuration file")
	tokenCacheFlag := flag.String("token-cache", "data/token_cache.json", "path to Microsoft OAuth token cache")
	authCacheFlag := flag.String("auth-cache", "", "alias for -token-cache")
	xstsCacheFlag := flag.String("xsts-cache", "data/xsts_cache.json", "path to Xbox Live XSTS token cache")
	debugFlag := flag.Bool("debug", false, "print packet-level handshake diagnostics")
	logToFileFlag := flag.Bool("log-to-file", true, "enable/disable writing logs to daily rotating files in logs/")
	noFileLogFlag := flag.Bool("no-file-log", false, "disable writing logs to daily rotating files in logs/")
	skinFile := flag.String("skin", "", "bot skin configuration (.json) or direct skin image (.png)")
	localFlag := flag.Bool("local", false, "connect to a local/LAN singleplayer world (127.0.0.1)")
	hostFlag := flag.String("host", "", "override server host (e.g. 127.0.0.1)")
	portFlag := flag.Int("port", 0, "override server port (e.g. 19132)")
	offlineFlag := flag.Bool("offline", false, "connect without Microsoft authentication (LAN mode)")
	botNameFlag := flag.String("name", "Bebot", "bot display name (used in offline/LAN mode)")
	renewFlag := flag.Bool("renew", false, "generate a fresh identity/UUID for offline/LAN mode instead of reusing saved UUID")
	offlineUUIDFlag := flag.String("offline-uuid-file", bauth.OfflineUUIDFile, "path to offline UUID cache file")
	botsFlag := flag.String("bots", "", "comma-separated bot names under data/bots/ (or \"all\") to run multiple bots in one process")
	pprofFlag := flag.String("pprof", "", "bind address for net/http/pprof diagnostics (e.g. :6060 or localhost:6060)")
	blockPaletteFlag := flag.String("block-palette", "", "path to custom block palette file (.nbt or .json)")
	flag.Parse()

	resolvedConfig := *configPath
	if !isFlagPassed("config") {
		if _, err := os.Stat("config.toml"); err == nil {
			resolvedConfig = "config.toml"
		}
	}

	if isFlagPassed("bots") || !isFlagPassed("config") {
		botSpecs, staggerMs := resolveMultiBotSelection(*botsFlag, isFlagPassed("bots"))
		if isFlagPassed("bots") && len(botSpecs) == 0 {
			log.Printf("bebot: no bot folders with config.json found under data/bots/ (filter=%q)\n", *botsFlag)
			return
		}
		if len(botSpecs) > 0 {
			if *pprofFlag != "" {
				go func() {
					log.Printf("bebot: starting pprof diagnostics server on %s\n", *pprofFlag)
					if err := http.ListenAndServe(*pprofFlag, nil); err != nil && !errors.Is(err, http.ErrServerClosed) {
						log.Printf("bebot: pprof server error: %v\n", err)
					}
				}()
			}
			enableFileLog := true
			if isFlagPassed("log-to-file") {
				enableFileLog = *logToFileFlag
			}
			if *noFileLogFlag {
				enableFileLog = false
			}
			runMultiBot(botSpecs, multiBotFlags{
				enableFileLog:    enableFileLog,
				local:            *localFlag,
				host:             *hostFlag,
				port:             *portFlag,
				offlinePassed:    isFlagPassed("offline"),
				offline:          *offlineFlag,
				renew:            *renewFlag,
				debug:            *debugFlag,
				blockPalettePath: *blockPaletteFlag,
				staggerMs:        staggerMs,
			})
			return
		}
	}

	cfg, err := config.LoadConfig(resolvedConfig)
	if err != nil {
		log.Println("bebot:", err)
		return
	}

	// Initialize daily file logger (enabled by default, configurable via config or CLI flags)
	enableFileLog := config.LogToFileOn(cfg)
	if isFlagPassed("log-to-file") {
		enableFileLog = *logToFileFlag
	}
	if *noFileLogFlag {
		enableFileLog = false
	}

	if enableFileLog {
		fileLogger := logger.NewDailyLogger("logs")
		defer fileLogger.Close()
		log.SetOutput(logger.NewFormatWriter(io.MultiWriter(os.Stderr, fileLogger)))
	}

	if *pprofFlag != "" {
		go func() {
			log.Printf("bebot: starting pprof diagnostics server on %s\n", *pprofFlag)
			if err := http.ListenAndServe(*pprofFlag, nil); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("bebot: pprof server error: %v\n", err)
			}
		}()
	}
	if *localFlag {
		if *hostFlag == "" {
			*hostFlag = "127.0.0.1"
		}
		if *portFlag == 0 && cfg.Server.Port == 0 {
			cfg.Server.Port = 19132
		}
		if !isFlagPassed("offline") {
			*offlineFlag = true
		}
	}
	if *hostFlag != "" {
		cfg.Server.Host = *hostFlag
	}
	if *portFlag != 0 {
		cfg.Server.Port = *portFlag
	}
	if cfg.Server.Port == 0 {
		cfg.Server.Port = 19132
	}
	if cfg.Behaviour.WalkSpeed <= 0 {
		cfg.Behaviour.WalkSpeed = .15
	}
	if cfg.Behaviour.ReconnectBaseDelayMs <= 0 {
		cfg.Behaviour.ReconnectBaseDelayMs = 5000
	}
	if cfg.CommandsViaChat == nil {
		t := false
		cfg.CommandsViaChat = &t
	}
	resolvedTokenCache := *tokenCacheFlag
	if isFlagPassed("auth-cache") && *authCacheFlag != "" {
		resolvedTokenCache = *authCacheFlag
	} else if !isFlagPassed("token-cache") {
		if _, err := os.Stat("data/token_cache.json"); os.IsNotExist(err) {
			if _, err := os.Stat("token_cache.json"); err == nil {
				resolvedTokenCache = "token_cache.json"
			}
		}
	}

	resolvedXSTSCache := *xstsCacheFlag
	if !isFlagPassed("xsts-cache") {
		if _, err := os.Stat("data/xsts_cache.json"); os.IsNotExist(err) {
			if _, err := os.Stat("xsts_cache.json"); err == nil {
				resolvedXSTSCache = "xsts_cache.json"
			}
		}
	}

	rawSkinTarget := *skinFile
	if !isFlagPassed("skin") || rawSkinTarget == "" {
		if cfg.SkinFile != "" {
			rawSkinTarget = cfg.SkinFile
		} else {
			rawSkinTarget = "data/skin.json"
		}
	}

	skinCfg, resolvedSavePath, err := config.ResolveSkinConfig(rawSkinTarget, "data/skin.json", cfg.Skin)
	if err != nil {
		log.Printf("bebot: skin: %v (using fallback)\n", err)
	}
	cfg.Skin = skinCfg
	log.Printf("bebot: skin config: type=%s path=%s skin=%s override=%v (save file: %s)\n",
		cfg.Skin.Type, cfg.Skin.Path, cfg.Skin.Skin, config.OverrideAppearanceOn(cfg.Skin), resolvedSavePath)

	resolvedOfflineUUID := *offlineUUIDFlag
	if !isFlagPassed("offline-uuid-file") {
		if _, err := os.Stat(bauth.OfflineUUIDFile); os.IsNotExist(err) {
			if _, err := os.Stat("offline_uuid.json"); err == nil {
				resolvedOfflineUUID = "offline_uuid.json"
			}
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var source oauth2.TokenSource
	var xblCache *mauth.XBLTokenCache
	var offlineUUID uuid.UUID
	if !*offlineFlag {
		var err error
		source, err = bauth.LoadAuthSource(resolvedTokenCache)
		if err != nil {
			log.Println("bebot: authentication failed:", err)
			return
		}
		xblCache = bauth.LoadXBLCache(resolvedXSTSCache, source)
	} else {
		offlineUUID = bauth.LoadOrGenerateOfflineUUID(resolvedOfflineUUID, *botNameFlag, *renewFlag)
		log.Printf("bebot: running in offline/LAN mode as %q [UUID: %s] (no Microsoft authentication)\n", *botNameFlag, offlineUUID.String())
	}

	b := bot.New(bot.Options{
		Config:           cfg,
		ConfigPath:       *configPath,
		SkinPath:         resolvedSavePath,
		Source:           source,
		XBLCache:         xblCache,
		XSTSCachePath:    resolvedXSTSCache,
		Offline:          *offlineFlag,
		BotName:          *botNameFlag,
		OfflineUUID:      offlineUUID,
		OfflineUUIDPath:  resolvedOfflineUUID,
		Local:            *localFlag,
		Debug:            *debugFlag,
		BlockPalettePath: *blockPaletteFlag,
	})

	go b.Run(ctx)

	go func() {
		s := bufio.NewScanner(os.Stdin)
		for s.Scan() {
			line := strings.TrimSpace(s.Text())
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "/") {
				b.RunCommand(line)
				continue
			}
			b.ConsoleCommand(line)
		}
	}()

	<-ctx.Done()
	b.Close()
}

type multiBotFlags struct {
	enableFileLog    bool
	local            bool
	host             string
	port             int
	offlinePassed    bool
	offline          bool
	renew            bool
	debug            bool
	blockPalettePath string
	staggerMs        int
}

type botManifest struct {
	StaggerMs int                `json:"stagger_ms"`
	Bots      []botManifestEntry `json:"bots"`
}

type botManifestEntry struct {
	Name    string `json:"name"`
	Label   string `json:"label,omitempty"`
	Enabled bool   `json:"enabled"`
	Offline *bool  `json:"offline,omitempty"`
}

// resolveMultiBotSelection reads bot.json when present (and -bots wasn't explicitly set);
// otherwise it falls back to scanning data/bots/*/.
func resolveMultiBotSelection(filter string, botsFlagPassed bool) ([]botManifestEntry, int) {
	if !botsFlagPassed {
		if data, err := os.ReadFile("bot.json"); err == nil {
			var m botManifest
			if err := json.Unmarshal(data, &m); err != nil {
				log.Printf("bebot: failed to parse bot.json: %v\n", err)
			} else {
				var specs []botManifestEntry
				for _, entry := range m.Bots {
					if !entry.Enabled || strings.TrimSpace(entry.Name) == "" {
						continue
					}
					cfgPath := filepath.Join("data", "bots", entry.Name, "config.json")
					if _, statErr := os.Stat(cfgPath); statErr == nil {
						specs = append(specs, entry)
					} else {
						log.Printf("bebot: skipping bot %q in bot.json (missing %s)\n", entry.Name, cfgPath)
					}
				}
				return specs, m.StaggerMs
			}
		}
	}
	names := discoverBots(filter)
	specs := make([]botManifestEntry, len(names))
	for i, n := range names {
		specs[i] = botManifestEntry{Name: n, Enabled: true}
	}
	return specs, 0
}

type prefixWriter struct {
	prefix []byte
	out    io.Writer
}

func (pw prefixWriter) Write(p []byte) (int, error) {
	lines := strings.Split(string(p), "\n")
	for i, line := range lines {
		if i == len(lines)-1 && line == "" {
			continue
		}
		if _, err := pw.out.Write(pw.prefix); err != nil {
			return 0, err
		}
		if _, err := io.WriteString(pw.out, line+"\n"); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// discoverBots returns sorted bot folder names under data/bots/ containing a config.json.
// If filter is non-empty and not "all", only matching names are returned.
func discoverBots(filter string) []string {
	entries, err := os.ReadDir(filepath.Join("data", "bots"))
	if err != nil {
		return nil
	}
	var allowed map[string]bool
	if trimmed := strings.TrimSpace(filter); trimmed != "" && !strings.EqualFold(trimmed, "all") {
		allowed = make(map[string]bool)
		for _, part := range strings.Split(trimmed, ",") {
			if name := strings.TrimSpace(part); name != "" {
				allowed[strings.ToLower(name)] = true
			}
		}
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if allowed != nil && !allowed[strings.ToLower(name)] {
			continue
		}
		if _, err := os.Stat(filepath.Join("data", "bots", name, "config.json")); err == nil {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func runMultiBot(specs []botManifestEntry, flags multiBotFlags) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sharedRegistry := bot.NewBlockRegistry()
	type botEntry struct {
		name   string
		label  string
		b      *bot.Bot
		logger *logger.DailyLogger
	}
	var entries []botEntry
	byName := make(map[string]*bot.Bot, len(specs)*2)

	for _, spec := range specs {
		name := spec.Name
		label := strings.TrimSpace(spec.Label)
		if label == "" {
			label = name
		}
		botDir := filepath.Join("data", "bots", name)
		cfgPath := filepath.Join(botDir, "config.json")
		cfg, err := config.LoadConfig(cfgPath)
		if err != nil {
			log.Printf("bebot: [%s] failed to load %s: %v\n", label, cfgPath, err)
			continue
		}
		if flags.local {
			if flags.host == "" {
				cfg.Server.Host = "127.0.0.1"
			}
			if flags.port == 0 && cfg.Server.Port == 0 {
				cfg.Server.Port = 19132
			}
		}
		if flags.host != "" {
			cfg.Server.Host = flags.host
		}
		if flags.port != 0 {
			cfg.Server.Port = flags.port
		}
		if cfg.Server.Port == 0 {
			cfg.Server.Port = 19132
		}
		if cfg.Behaviour.WalkSpeed <= 0 {
			cfg.Behaviour.WalkSpeed = .15
		}
		if cfg.Behaviour.ReconnectBaseDelayMs <= 0 {
			cfg.Behaviour.ReconnectBaseDelayMs = 5000
		}
		if cfg.CommandsViaChat == nil {
			t := false
			cfg.CommandsViaChat = &t
		}

		tokenCachePath := filepath.Join(botDir, "token_cache.json")
		xstsCachePath := filepath.Join(botDir, "xsts_cache.json")
		offlineUUIDPath := filepath.Join(botDir, "offline_uuid.json")
		waypointsPath := filepath.Join(botDir, "waypoints.json")
		defaultSkinPath := filepath.Join(botDir, "skin.json")
		rawSkin := cfg.SkinFile
		if rawSkin == "" {
			rawSkin = defaultSkinPath
		}
		skinCfg, resolvedSkinPath, err := config.ResolveSkinConfig(rawSkin, defaultSkinPath, cfg.Skin)
		if err != nil {
			log.Printf("bebot: [%s] skin: %v (using fallback)\n", label, err)
		}
		cfg.Skin = skinCfg

		offline := flags.offline
		if flags.offlinePassed {
			offline = flags.offline
		} else if spec.Offline != nil {
			offline = *spec.Offline
		} else if strings.HasPrefix(strings.ToLower(name), "local-") {
			offline = true
		} else if strings.HasPrefix(strings.ToLower(name), "player-") {
			offline = false
		} else if flags.local {
			offline = true
		}

		var source oauth2.TokenSource
		var xblCache *mauth.XBLTokenCache
		var offlineUUID uuid.UUID
		if !offline {
			source, err = bauth.LoadAuthSource(tokenCachePath)
			if err != nil {
				log.Printf("bebot: [%s] auth failed: %v\n", label, err)
				continue
			}
			xblCache = bauth.LoadXBLCache(xstsCachePath, source)
		} else {
			offlineUUID = bauth.LoadOrGenerateOfflineUUID(offlineUUIDPath, label, flags.renew)
		}

		var daily *logger.DailyLogger
		var logWriter io.Writer = logger.NewFormatWriter(prefixWriter{
			prefix: []byte("[" + label + "] "),
			out:    os.Stderr,
		})
		if flags.enableFileLog {
			daily = logger.NewDailyLogger(filepath.Join("logs", name))
			logWriter = logger.NewFormatWriter(io.MultiWriter(
				prefixWriter{prefix: []byte("[" + label + "] "), out: os.Stderr},
				daily,
			))
		}

		b := bot.New(bot.Options{
			Config:           cfg,
			ConfigPath:       cfgPath,
			SkinPath:         resolvedSkinPath,
			WaypointsPath:    waypointsPath,
			Source:           source,
			XBLCache:         xblCache,
			XSTSCachePath:    xstsCachePath,
			Offline:          offline,
			BotName:          label,
			OfflineUUID:      offlineUUID,
			OfflineUUIDPath:  offlineUUIDPath,
			Local:            flags.local,
			Debug:            flags.debug,
			BlockPalettePath: flags.blockPalettePath,
			BlockRegistry:    sharedRegistry,
			LogWriter:        logWriter,
		})
		entries = append(entries, botEntry{name: name, label: label, b: b, logger: daily})
		byName[strings.ToLower(name)] = b
		byName[strings.ToLower(label)] = b
		modeStr := "auth"
		if offline {
			modeStr = "local"
		}
		log.Printf("bebot: started bot %q [%s] (folder=%s, logs=logs/%s/)\n", label, modeStr, name, name)
		go b.Run(ctx)
		if flags.staggerMs > 0 {
			select {
			case <-ctx.Done():
				break
			case <-time.After(time.Duration(flags.staggerMs) * time.Millisecond):
			}
		}
	}

	if len(entries) == 0 {
		log.Println("bebot: no bots started.")
		return
	}

	activeIdx := 0
	sendTo := func(target *bot.Bot, line string) {
		if strings.HasPrefix(line, "/") {
			target.RunCommand(line)
			return
		}
		target.ConsoleCommand(line)
	}

	go func() {
		s := bufio.NewScanner(os.Stdin)
		for s.Scan() {
			line := strings.TrimSpace(s.Text())
			if line == "" {
				continue
			}
			lower := strings.ToLower(line)
			if lower == "bots" {
				var parts []string
				for i, e := range entries {
					mark := ""
					if i == activeIdx {
						mark = "*"
					}
					parts = append(parts, mark+e.label)
				}
				log.Printf("bebot: bots: %s (active=%s; use 'use <name>', '@<name> <cmd>', '@all <cmd>')\n",
					strings.Join(parts, ", "), entries[activeIdx].label)
				continue
			}
			if strings.HasPrefix(lower, "use ") {
				want := strings.ToLower(strings.TrimSpace(line[4:]))
				found := false
				for i, e := range entries {
					if strings.ToLower(e.name) == want || strings.ToLower(e.label) == want {
						activeIdx = i
						log.Printf("bebot: active console target set to %q\n", e.label)
						found = true
						break
					}
				}
				if !found {
					log.Printf("bebot: unknown bot %q\n", want)
				}
				continue
			}
			if strings.HasPrefix(line, "@") {
				sp := strings.IndexByte(line, ' ')
				if sp > 1 {
					targetName := strings.ToLower(line[1:sp])
					cmd := strings.TrimSpace(line[sp+1:])
					if cmd == "" {
						continue
					}
					if targetName == "all" {
						for _, e := range entries {
							sendTo(e.b, cmd)
						}
						continue
					}
					if target, ok := byName[targetName]; ok {
						sendTo(target, cmd)
						continue
					}
					log.Printf("bebot: unknown bot %q\n", targetName)
					continue
				}
			}
			sendTo(entries[activeIdx].b, line)
		}
	}()

	<-ctx.Done()
	for _, e := range entries {
		e.b.Close()
		if e.logger != nil {
			_ = e.logger.Close()
		}
	}
}
