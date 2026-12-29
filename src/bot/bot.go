package bot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	bauth "bebot/src/auth"
	"bebot/src/config"
	"bebot/src/pathfind"
	"bebot/src/waypoint"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft"
	mauth "github.com/sandertv/gophertunnel/minecraft/auth"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"golang.org/x/oauth2"
)

type botMode uint8

const (
	modeIdle botMode = iota
	modeMoving
	modeFollowing
	modeMimic
	modeCamic
	modeLookAt
)

// headshakeMode drives the bot's scripted head motion: "yes" bobs the head
// up/down (pitch), "no" turns it left/right (yaw).
type headshakeMode uint8

const (
	headshakeNone headshakeMode = iota
	headshakeYes
	headshakeNo
)

// headshake*Ticks tune the animation cadence (1 tick = 50ms).
const (
	headshakeSwingTicks = 8  // ticks for a single quarter-swing
	headshakePeriod     = 32 // ticks for a full left-to-left / up-to-up cycle
	headshakeOnceTicks  = 96 // ticks (~4.8s, 3 cycles) before a non-repeat shake stops
)

// defaultEmoteLength is the default number of ticks (50ms) the bot reports an
// emote lasts and the interval at which a repeating emote is resent.
const defaultEmoteLength = 60

// stackRequest tracks an in-flight ItemStackRequest so the ItemStackResponse
// handler can deliver the matching status back to the sender.
type stackRequest struct {
	id   int32
	resp chan uint8
}

type player struct {
	name                                   string
	accountUUID                            uuid.UUID
	id                                     uint64
	uniqueID                               int64
	online                                 bool
	hasLocation                            bool
	position                               mgl32.Vec3
	yaw, pitch                             float32
	sprinting, sneaking, swimming, jumping bool
	swinging, usingItem                    bool
	lastSwing                              time.Time
}

type noteFloorQueueEntry struct {
	Path     string
	Mode     string
	Unsafe   bool
	Turbo    bool
	SpeedTPS float64
}

type pendingSay struct {
	id     uuid.UUID
	text   string
	target string
}

type commandResult struct {
	key    string
	params []string
	text   string
}

// Bot is the core player bot instance.
type Bot struct {
	cfg                          config.Config
	source                       oauth2.TokenSource
	mu                           sync.Mutex
	conn                         *minecraft.Conn
	pos                          mgl32.Vec3
	last                         mgl32.Vec3
	tick                         uint64
	moving                       bool
	quitting                     bool
	players                      map[string]player
	playersByID                  map[uint64]string
	playersByUniqueID            map[int64]string
	playerListReady              bool
	playerEventsAfter            time.Time
	waypoints                    map[string]waypoint.Waypoint
	fromConsole                  bool
	whisperTarget                string
	commandSender                string
	offlineSayNoOp               bool
	offlineMeNoOp                bool
	pendingSays                  []pendingSay
	focusActive                  bool
	focusTarget                  string
	isFocused                    bool
	worldTime                    int64
	startGameTime                int64
	capture                      chan commandResult
	mode                         botMode
	entities                     map[int64]string
	followTarget, mimicTarget    string
	lookAtTarget                 string
	lookAtPos                    *mgl32.Vec3
	nearestLookAtKey             string
	nearestLookAtNextTick        uint64
	moveTarget                   mgl32.Vec3
	spawnPos                     protocol.BlockPos
	isSleeping                   bool
	entityID                     uint64
	entityUniqueID               int64
	dimension                    int32
	gameMode                     int32
	serverAuthoritativeInventory bool
	itemRequestID                int32
	stackPending                 map[int32]chan uint8
	containerOpen                chan struct{}
	containerContent             chan struct{}
	noteBlockUpdated             chan protocol.BlockPos
	noteBlockWaitPos             *protocol.BlockPos
	noteBlockPitches             map[protocol.BlockPos]int
	noteSpamCancel               context.CancelFunc
	noteLeftQueue                []protocol.BlockPos
	creativeBreakQueue           []protocol.BlockPos
	noteFloorBlocks              []protocol.BlockPos
	noteFloorMap                 map[int]protocol.BlockPos
	noteFloorMultiMap            map[uint32]protocol.BlockPos
	noteFloorMode                string
	noteFloorLayout              string
	noteFloorCancel              context.CancelFunc
	noteFloorGen                 uint64
	noteFloorDone                chan struct{}
	noteFloorList                []string
	noteFloorSeekCh              chan time.Duration
	noteFloorPauseCh             chan bool
	noteFloorPaused              bool
	noteFloorPausedAt            time.Time
	noteFloorQueue               []noteFloorQueueEntry
	noteFloorPlayer              *noteFloorTickPlayer
	noteFloorTunedSong           string
	noteFloorState               string
	noteFloorCurrentSong         string
	noteFloorStartedAt           time.Time
	noteFloorTotalDur            time.Duration
	containerActive              bool
	containerOpening             bool
	containerContentReceived     bool
	containerWindowID            byte
	containerType                byte
	containerPos                 protocol.BlockPos
	containerContainerID         byte
	containerItems               map[byte]protocol.ItemInstance
	dynamicContainerItems        map[uint32][]protocol.ItemInstance
	containerTileEntities        map[protocol.BlockPos]map[string]any
	containerRuntimeIDUpdated    chan uint32
	lastSentPacketDesc           string
	lastSentPacketTime           time.Time
	lastRecvPacketDesc           string
	lastRecvPacketTime           time.Time
	lastDisconnectMsg            string
	blockRuntimeIDs              map[protocol.BlockPos]uint32
	blockRuntimeIDUpdated        chan protocol.BlockPos
	placePending                 *protocol.UseItemTransactionData
	placePendingSwing            bool
	invMu                        sync.Mutex
	facingYaw, facingPitch       float32
	idleYaw, idlePitch           float32
	velocityY                    float32
	jumpBaseY                    float32
	jumpIntervalTicks            int
	jumpTicks                    int
	stuckTicks                   int
	lastJump, lastSwing, lastUse bool
	breakTarget                  *protocol.BlockPos
	breakTicks                   int
	breakAnimation               bool
	breakRepeat                  bool
	breakUntilAir                bool
	abortBreakTarget             *protocol.BlockPos
	lastBreakTarget              *protocol.BlockPos
	inventory                    []protocol.ItemInstance
	offhand                      protocol.ItemInstance
	armor                        [4]protocol.ItemInstance
	hotbarSlot                   byte
	heldItem                     protocol.ItemInstance
	autoEquipRunning             bool
	autoEquipPending             bool
	autoEatCooldownTicks         int
	isDead                       bool
	deathSavedForRespawn         bool
	mimicLastPos                 mgl32.Vec3
	mimicPosSet                  bool
	mimicSneaking, mimicSwimming bool
	sneaking, sentSneaking       bool
	headshake                    headshakeMode
	headshakeRepeat              bool
	headshakeTicks               int
	emotes                       map[string]string
	emoteID                      string
	emoteRepeat                  bool
	payback                      bool
	killTarget                   string
	lastHealth                   int32
	healthKnown                  bool
	autoFish                     bool
	fishingHookID                uint64
	emoteLength                  uint32
	emoteNextTick                uint64
	selfUUID                     uuid.UUID
	configPath                   string
	savedCfg                     config.Config
	skinPath                     string
	waypointsPath                string
	botLogger                    *log.Logger
	reconnectDelay               time.Duration
	xblCache                     *mauth.XBLTokenCache
	xstsCachePath                string
	mineQueue                    []protocol.BlockPos
	mineTotal                    int
	mineCount                    int
	mineActive                   bool
	mineCurrent                  *protocol.BlockPos
	mineStuckTicks               int
	mineTicksReq                 int
	mineBoxMin                   protocol.BlockPos
	mineBoxMax                   protocol.BlockPos
	mineContinuous               bool
	mineRepeat                   bool
	mineFaceAccurate             bool
	offline                      bool
	botName                      string
	offlineUUID                  uuid.UUID
	offlineUUIDPath              string
	local                        bool
	itemNamesByID                map[int32]string
	mineAttempts                 map[protocol.BlockPos]int
	mineAirRuntimeIDs            map[uint32]bool
	knownAirBlocks               map[protocol.BlockPos]bool
	unmineableBlocks             map[protocol.BlockPos]bool
	mineFastBreak                bool
	hasteLevel                   int32
	mineTimeoutSec               float64
	mineBlockStart               time.Time
	mineInitialDone              bool
	mineLastFinishedPos          protocol.BlockPos
	mineLastFinishedTick         uint64
	mineLastWasBroken            bool
	mineBreakInitialRuntimeID    uint32
	mineBreakInitialKnown        bool
	mineWaitingForBlocks         bool
	lastPacketTime               atomic.Int64
	pathGapJumpSprint            bool
	hunger                       float32
	hungerKnown                  bool
	serverSpeed                  float32
	serverSpeedKnown             bool
	stallTicks                   int
	bundleTestActive             bool
	bundleTestCancel             context.CancelFunc
	dropLoopActive               bool
	dropLoopCancel               context.CancelFunc
	dropLoopRandom               bool
	dropLoopTicks                int
	spinActive                   bool
	spinDirection                float32
	spinSpeed                    float32
	eating                       bool
	eatTicks                     int
	eatMaxTicks                  int
	waypointGroups               map[uuid.UUID]int64
	serverUseHashes              bool
	serverCustomBlocks           []protocol.BlockEntry
	actualAirRID                 uint32
	chunkCache                   *ChunkCache
	blockRegistry                *BlockRegistry
	blockPalettePath             string
	testReplyHook                func(string)

	// Pathfinding state
	pathActive        bool
	pathMoves         []pathfind.Move
	pathNodes         []protocol.BlockPos
	pathIndex         int
	pathTargetPos     protocol.BlockPos
	pathTargetName    string
	pathStuckTicks    int
	pathNodeTicks     int
	pathReplanCount    int
	pathChunkWaitTicks int
	testAllowChunkWait bool
	pathTargetMinDist  float64
	pathLastPos       mgl32.Vec3
	pathPlanner          *pathfind.Planner
	pathOptions          *pathfind.SearchOptions
	pathContinue         bool
	pathContinueWaiting  bool
	pathContinuePlayer   string
	pathContinueTarget   protocol.BlockPos
	pathContinueRetryTick      uint64
	pathContinueStuckSinceTick uint64
	pathContinueStuckSent      bool
	lastDoorInteractPos  protocol.BlockPos
	lastDoorInteractTick uint64
	lastScaffoldPos      protocol.BlockPos
	lastScaffoldTick     uint64

	// Patrol & Stash state
	patrolActive  bool
	patrolLoop    bool
	patrolIndex   int
	patrolNames   []string
	patrolTargets []protocol.BlockPos
	stashTarget   *protocol.BlockPos
	stashAuto     bool
	stashRunning  bool
	stashKeep     []string
	stashDeposit  []string

	// Formation & Event Triggers
	followOffsetX float32
	followOffsetZ float32
	triggers      []eventTrigger
	nextTriggerID int
}

// canGapJumpLocked reports whether the bot has enough hunger/stamina (> 6)
// or is in Creative mode to sprint-jump across 1-2 block gaps.
// Caller must hold b.mu.
func (b *Bot) canGapJumpLocked() bool {
	if b.gameMode == 1 || b.gameMode == 4 {
		return true
	}
	if !b.hungerKnown {
		return true
	}
	return b.hunger > 6.0
}

// hasPlaceableBlockLocked reports whether the bot has at least one placeable
// block in its inventory (0..35). Caller must hold b.mu.
func (b *Bot) hasPlaceableBlockLocked() bool {
	for i, item := range b.inventory {
		if i >= 36 || item.Stack.Count == 0 {
			continue
		}
		name := b.itemNameLocked(item.Stack.ItemType.NetworkID)
		if isPlaceableBlockItem(name, item) {
			return true
		}
	}
	return false
}

// pathSearchOptions returns the configured A* search options, falling back to
// built-in defaults for bots constructed without a config (e.g. unit tests).
func (b *Bot) pathSearchOptions() pathfind.SearchOptions {
	var opts pathfind.SearchOptions
	if b.pathOptions == nil {
		opts = pathfind.DefaultSearchOptions()
	} else {
		opts = *b.pathOptions
	}
	b.mu.Lock()
	canSprintGap := b.canGapJumpLocked()
	allowDoors := config.RuleAutoDoorsOn(b.cfg)
	allowScaffold := config.RuleAutoScaffoldOn(b.cfg) && b.hasPlaceableBlockLocked()
	b.mu.Unlock()
	if !canSprintGap {
		opts.AllowSprintGap = false
	}
	opts.AllowDoors = allowDoors
	opts.AllowScaffold = allowScaffold
	return opts
}

// pathSearchOptionsFromConfig converts behaviour.pathfinding into engine options.
func pathSearchOptionsFromConfig(cfg config.Config) pathfind.SearchOptions {
	pf := cfg.Behaviour.Pathfinding
	opts := pathfind.DefaultSearchOptions()
	if pf.MaxNodes > 0 {
		opts.MaxNodes = pf.MaxNodes
	}
	if pf.TimeoutMs > 0 {
		opts.Timeout = time.Duration(pf.TimeoutMs) * time.Millisecond
	}
	if pf.AllowDiagonals != nil {
		opts.AllowDiagonals = *pf.AllowDiagonals
	}
	if pf.AllowDrops != nil {
		opts.AllowDrops = *pf.AllowDrops
	}
	if pf.AllowGapJumps != nil {
		opts.AllowGapJumps = *pf.AllowGapJumps
		opts.AllowSprintGap = *pf.AllowGapJumps
	}

	w := pf.Weights.Sanitized()
	opts.Weights = pathfind.Weights{
		WalkCardinal: w.WalkCardinal,
		WalkDiagonal: w.WalkDiagonal,
		StepUp:       w.StepUp,
		Drop1:        w.Drop1,
		Drop2:        w.Drop2,
		Drop3:        w.Drop3,
		WaterPenalty: w.WaterPenalty,
		ClimbUp:      w.ClimbUp,
		ClimbDown:    w.ClimbDown,
		GapJump:      w.GapJump,
		Vertical:     w.Vertical,
	}
	return opts
}

// ServerStallThreshold returns the configured duration without server packets before considering the server stalled.
func (b *Bot) ServerStallThreshold() time.Duration {
	return b.cfg.ServerStallThreshold()
}

// StallThrottleTicks returns the number of 50ms client ticks between throttled packets during stalls.
func (b *Bot) StallThrottleTicks() int {
	ticks := int(b.ServerStallThreshold() / (50 * time.Millisecond))
	if ticks < 2 {
		return 2
	}
	return ticks
}

// isServerStalled returns true if no packets have been received from the server within the configured stall threshold.
func (b *Bot) isServerStalled() bool {
	last := b.lastPacketTime.Load()
	if last == 0 {
		return false
	}
	return time.Since(time.Unix(0, last)) > b.ServerStallThreshold()
}

// markPacketReceived records the current timestamp as the latest server packet arrival.
func (b *Bot) markPacketReceived() {
	b.lastPacketTime.Store(time.Now().UnixNano())
}

// Options contains the configuration and initial state needed to create a Bot.
type Options struct {
	Config           config.Config
	ConfigPath       string
	SkinPath         string
	WaypointsPath    string
	Source           oauth2.TokenSource
	XBLCache         *mauth.XBLTokenCache
	XSTSCachePath    string
	Offline          bool
	BotName          string
	OfflineUUID      uuid.UUID
	OfflineUUIDPath  string
	Local            bool
	Debug            bool
	BlockPalettePath string
	BlockRegistry    *BlockRegistry
	LogWriter        io.Writer
}

var tracePackets bool
var tracedPackets atomic.Uint64

// SetTracePackets enables or disables low-level packet tracing.
func SetTracePackets(enabled bool) {
	tracePackets = enabled
}

// New creates and initializes a Bot instance.
func New(opts Options) *Bot {
	tracePackets = opts.Debug
	mineTimeout := opts.Config.Behaviour.Mining.TimeoutSec
	if mineTimeout <= 0 {
		mineTimeout = 3.0
	}

	palettePath := opts.BlockPalettePath
	if palettePath == "" {
		palettePath = opts.Config.BlockPalettePath
	}

	xstsCache := opts.XSTSCachePath
	if xstsCache == "" {
		xstsCache = "data/xsts_cache.json"
	}
	offlineUUIDFile := opts.OfflineUUIDPath
	if offlineUUIDFile == "" {
		offlineUUIDFile = bauth.OfflineUUIDFile
	}
	waypointsFile := opts.WaypointsPath
	if waypointsFile == "" {
		waypointsFile = waypoint.DefaultWaypointsFile
	}
	reg := opts.BlockRegistry
	if reg == nil {
		reg = NewBlockRegistry()
	}
	var botLogger *log.Logger
	if opts.LogWriter != nil {
		botLogger = log.New(opts.LogWriter, "", log.Ltime)
	}

	b := &Bot{
		cfg:                       opts.Config,
		source:                    opts.Source,
		offline:                   opts.Offline,
		botName:                   opts.BotName,
		offlineUUID:               opts.OfflineUUID,
		offlineUUIDPath:           offlineUUIDFile,
		local:                     opts.Local,
		players:                   make(map[string]player),
		entities:                  make(map[int64]string),
		mode:                      modeIdle,
		waypoints:                 waypoint.LoadWaypoints(waypointsFile),
		waypointsPath:             waypointsFile,
		botLogger:                 botLogger,
		emotes:                    loadEmotes(DefaultEmotesFile),
		configPath:                opts.ConfigPath,
		savedCfg:                  opts.Config,
		skinPath:                  opts.SkinPath,
		xblCache:                  opts.XBLCache,
		xstsCachePath:             xstsCache,
		itemNamesByID:             make(map[int32]string),
		isFocused:                 true,
		mineAttempts:              make(map[protocol.BlockPos]int),
		mineAirRuntimeIDs:         computeDefaultAirRuntimeIDs(true),
		knownAirBlocks:            make(map[protocol.BlockPos]bool),
		unmineableBlocks:          make(map[protocol.BlockPos]bool),
		mineTimeoutSec:            mineTimeout,
		blockRuntimeIDs:           make(map[protocol.BlockPos]uint32),
		blockRuntimeIDUpdated:     make(chan protocol.BlockPos, 16),
		containerTileEntities:     make(map[protocol.BlockPos]map[string]any),
		dynamicContainerItems:     make(map[uint32][]protocol.ItemInstance),
		containerRuntimeIDUpdated: make(chan uint32, 1),
		stackPending:              make(map[int32]chan uint8),
		chunkCache:                NewChunkCache(),
		blockRegistry:             reg,
		blockPalettePath:          palettePath,
	}
	b.pathPlanner = pathfind.NewPlanner()
	pathOpts := pathSearchOptionsFromConfig(opts.Config)
	b.pathOptions = &pathOpts
	debugDumpPacketText.Store(config.DebugDumpPacketTextOn(opts.Config))
	return b
}

func (b *Bot) actualAirRIDLocked() uint32 {
	if b.actualAirRID != 0 {
		return b.actualAirRID
	}
	if b.blockRegistry != nil {
		if airRID := b.blockRegistry.ActualAirRID(); airRID != 0 {
			return airRID
		}
	}
	if b.serverUseHashes {
		return HashBlockState("minecraft:air", nil)
	}
	return 0
}

// ActualAirRID returns the active runtime ID representing minecraft:air.
func dimensionName(dim int32) string {
	switch dim {
	case 0:
		return "overworld"
	case 1:
		return "nether"
	case 2:
		return "end"
	default:
		return fmt.Sprintf("dim_%d", dim)
	}
}

// applyGameModeUpdate updates b.gameMode and clears mode-specific queues immediately.
func (b *Bot) applyGameModeUpdate(gameMode int32, source string) {
	b.mu.Lock()
	b.gameMode = gameMode
	isCreative := gameMode == 1 || gameMode == 4
	var stopPlayer *noteFloorTickPlayer
	if isCreative {
		b.noteLeftQueue = nil
		if b.noteFloorPlayer != nil {
			stopPlayer = b.noteFloorPlayer
			b.noteFloorPlayer = nil
		}
	} else {
		b.creativeBreakQueue = nil
	}
	b.mu.Unlock()
	if stopPlayer != nil {
		stopPlayer.closeDone()
		b.reply("[NoteFloor] Stopped playback: switched to Creative mode (left-click destroys note blocks).")
	}
	log.Printf("bebot: received %s: gameMode=%d\n", source, gameMode)
}

// handleChangeDimension resets world caches and stops active world-coordinate
// tasks when the bot transitions between dimensions (Overworld/Nether/End).
func (b *Bot) handleChangeDimension(p *packet.ChangeDimension) {
	b.stopNoteFloor()
	b.stopNoteSpam()
	b.stopPath()
	b.stopBreaking()

	b.mu.Lock()
	b.dimension = p.Dimension
	b.pos = p.Position
	b.blockRuntimeIDs = make(map[protocol.BlockPos]uint32)
	b.noteFloorBlocks = nil
	b.noteFloorMap = make(map[int]protocol.BlockPos)
	b.noteFloorMultiMap = make(map[uint32]protocol.BlockPos)
	b.noteBlockPitches = make(map[protocol.BlockPos]int)
	b.noteLeftQueue = nil
	b.creativeBreakQueue = nil
	b.mineActive = false
	b.mineFaceAccurate = false
	b.mineQueue = nil
	b.mineCurrent = nil
	b.mineStuckTicks = 0
	cc := b.chunkCache
	chunkOn := cc != nil && cc.IsEnabled()
	var subPos protocol.SubChunkPos
	var missing []protocol.SubChunkOffset
	if chunkOn {
		subPos = protocol.SubChunkPos{
			int32(math.Floor(float64(p.Position.X()))) >> 4,
			int32(math.Floor(float64(p.Position.Y()))) >> 4,
			int32(math.Floor(float64(p.Position.Z()))) >> 4,
		}
		cc.Disable()
		cc.Enable(subPos)
		missing = cc.MissingOffsets()
	}
	b.mu.Unlock()

	if chunkOn && len(missing) > 0 {
		b.requestSubChunks(subPos, missing)
	}
	log.Printf("bebot: changed dimension to %s (%d) at (%.1f, %.1f, %.1f)\n",
		dimensionName(p.Dimension), p.Dimension, p.Position.X(), p.Position.Y(), p.Position.Z())
}

func (b *Bot) ActualAirRID() uint32 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.actualAirRIDLocked()
}

// SetActualAirRID updates the active air runtime ID across the bot and block registry.
func (b *Bot) SetActualAirRID(rid uint32) {
	b.mu.Lock()
	b.actualAirRID = rid
	if b.mineAirRuntimeIDs == nil {
		b.mineAirRuntimeIDs = make(map[uint32]bool)
	}
	b.mineAirRuntimeIDs[rid] = true
	b.mu.Unlock()

	if b.blockRegistry != nil {
		b.blockRegistry.SetActualAirRID(rid)
	}
}

// LoadPalette loads the block palette into the block registry.
func (b *Bot) LoadPalette() (int, string, error) {
	b.mu.Lock()
	palettePath := b.blockPalettePath
	useHashes := b.serverUseHashes
	customBlocks := b.serverCustomBlocks
	b.mu.Unlock()

	if b.blockRegistry == nil {
		b.blockRegistry = NewBlockRegistry()
	}
	b.blockRegistry.SetActualAirRID(b.ActualAirRID())
	b.blockRegistry.InitFromGameData(useHashes, customBlocks, palettePath)

	if !b.blockRegistry.IsLoaded() || b.blockRegistry.Count() == 0 {
		return 0, "", fmt.Errorf("could not find or load valid palette from %q or fallback paths", palettePath)
	}
	return b.blockRegistry.Count(), b.blockRegistry.Version(), nil
}

// UnloadPalette unloads the block palette from memory, freeing memory while retaining air runtime ID.
func (b *Bot) UnloadPalette() {
	if b.blockRegistry != nil {
		b.blockRegistry.Unload()
	}
	runtime.GC()
	debug.FreeOSMemory()
}

func (b *Bot) markPacketSent(desc string) {
	b.mu.Lock()
	b.lastSentPacketDesc = desc
	b.lastSentPacketTime = time.Now()
	b.mu.Unlock()
}

func (b *Bot) markPacketReceivedDesc(desc string) {
	b.lastPacketTime.Store(time.Now().UnixNano())
	b.mu.Lock()
	b.lastRecvPacketDesc = desc
	b.lastRecvPacketTime = time.Now()
	b.mu.Unlock()
}

func (b *Bot) logDisconnectDiagnostics(err error) {
	if !tracePackets {
		return
	}
	b.mu.Lock()
	lastSent := b.lastSentPacketDesc
	lastSentTime := b.lastSentPacketTime
	lastRecv := b.lastRecvPacketDesc
	lastRecvTime := b.lastRecvPacketTime
	disconnectMsg := b.lastDisconnectMsg
	pos := b.pos
	mode := b.mode
	tick := b.tick
	containerOpening := b.containerOpening
	containerActive := b.containerActive
	containerPos := b.containerPos
	b.mu.Unlock()

	now := time.Now()
	var sentAgo, recvAgo string
	if !lastSentTime.IsZero() {
		sentAgo = fmt.Sprintf("%v ago", now.Sub(lastSentTime).Round(time.Millisecond))
	} else {
		sentAgo = "none"
	}
	if !lastRecvTime.IsZero() {
		recvAgo = fmt.Sprintf("%v ago", now.Sub(lastRecvTime).Round(time.Millisecond))
	} else {
		recvAgo = "none"
	}

	log.Printf("bebot: ===== DISCONNECT DIAGNOSTICS =====\n")
	log.Printf("bebot: error: %v\n", err)
	if disconnectMsg != "" {
		log.Printf("bebot: server message: %q\n", disconnectMsg)
	}
	log.Printf("bebot: last packet sent: %s (%s)\n", lastSent, sentAgo)
	log.Printf("bebot: last packet recv: %s (%s)\n", lastRecv, recvAgo)
	log.Printf("bebot: bot state: pos=(%.2f, %.2f, %.2f) mode=%d tick=%d\n", pos.X(), pos.Y(), pos.Z(), mode, tick)
	if containerOpening || containerActive {
		log.Printf("bebot: container interaction: active=%v opening=%v target=%v\n", containerActive, containerOpening, containerPos)
	}
	if err != nil && strings.Contains(err.Error(), "SCTP transport closed") {
		log.Printf("bebot: hint: remote host (Bedrock client/server) closed the SCTP channel. Common causes: host closed/paused LAN world, or host anti-cheat rejected an invalid packet/out-of-range action.\n")
	}
	log.Printf("bebot: ===================================\n")
}

// playerEyePos returns the player's eye/camera position.
// In Minecraft Bedrock edition, player coordinates in MovePlayer, Respawn and PlayerAuthInput
// are already transmitted at eye height (~1.62 blocks above the block surface).
// If the position does not already include an eye offset (fraction < 0.2), 1.62 is added.
func (b *Bot) playerEyePos() mgl32.Vec3 {
	b.mu.Lock()
	pos := b.pos
	b.mu.Unlock()
	frac := pos.Y() - float32(math.Floor(float64(pos.Y())))
	if frac < 0.2 {
		return pos.Add(mgl32.Vec3{0, 1.62, 0})
	}
	return pos
}

// Run starts the main bot connect and reconnect loop.
func (b *Bot) Run(ctx context.Context) {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("bebot: FATAL bot panic: %v\n%s\n", recovered, debug.Stack())
			b.Close()
		}
	}()
	b.mu.Lock()
	b.reconnectDelay = config.BaseReconnectDelay(b.cfg)
	b.mu.Unlock()
	for !b.quitting {
		if err := b.connect(ctx); err != nil && !b.quitting {
			log.Println("bebot: disconnected:", err)
		}
		if b.quitting || ctx.Err() != nil {
			return
		}
		b.mu.Lock()
		delay := b.reconnectDelay
		b.mu.Unlock()
		log.Printf("bebot: reconnecting in %s\n", delay)
		time.Sleep(delay)
		b.mu.Lock()
		if b.reconnectDelay < time.Minute {
			b.reconnectDelay += 5 * time.Second
			if b.reconnectDelay > time.Minute {
				b.reconnectDelay = time.Minute
			}
		}
		b.mu.Unlock()
	}
}

// Close disconnects and stops the bot connection cleanly.
func (b *Bot) Close() {
	b.mu.Lock()
	c := b.conn
	b.conn = nil
	b.quitting = true
	b.mu.Unlock()

	if c != nil {
		_ = c.WritePacket(&packet.Disconnect{HideDisconnectionScreen: true, Message: "Client shutting down"})
		_ = c.Flush()
		_ = c.Close()
		runtime.GC()
	}
}

// Reconnect cleanly disconnects from the current server and triggers the reconnect loop without quitting.
func (b *Bot) Reconnect() {
	b.mu.Lock()
	c := b.conn
	b.conn = nil
	b.reconnectDelay = config.BaseReconnectDelay(b.cfg)
	b.mu.Unlock()

	if c != nil {
		_ = c.WritePacket(&packet.Disconnect{HideDisconnectionScreen: true, Message: "Client reconnecting"})
		_ = c.Flush()
		_ = c.Close()
		runtime.GC()
	}
}

var debugDumpPacketText atomic.Bool

// TracePacket logs packet metadata when debug tracing is enabled.
func TracePacket(header packet.Header, payload []byte, src, dst net.Addr) {
	if !tracePackets {
		return
	}
	if (header.PacketID == packet.IDText || header.PacketID == packet.IDChat) && !debugDumpPacketText.Load() {
		return
	}
	n := tracedPackets.Add(1)
	if n > 200 && header.PacketID != packet.IDDisconnect && header.PacketID != packet.IDText && header.PacketID != packet.IDChat && header.PacketID != packet.IDStartGame && header.PacketID != packet.IDPlayStatus && header.PacketID != packet.IDResourcePacksInfo && header.PacketID != packet.IDResourcePackStack && header.PacketID != packet.IDResourcePackClientResponse && header.PacketID != packet.IDSetLocalPlayerAsInitialised && header.PacketID != packet.IDRequestChunkRadius && header.PacketID != packet.IDChunkRadiusUpdated {
		return
	}
	from, to := "?", "?"
	if src != nil {
		from = src.String()
	}
	if dst != nil {
		to = dst.String()
	}
	log.Printf("bebot: PACKET #%d id=%d bytes=%d %s -> %s\n", n, header.PacketID, len(payload), from, to)
}

// ExplainError formats network and Minecraft protocol errors into human-readable strings.
func ExplainError(err error) string {
	if err == nil {
		return "<nil>"
	}
	var disconnect minecraft.DisconnectError
	if errors.As(err, &disconnect) {
		return fmt.Sprintf("server disconnect: %s", disconnect.Error())
	}
	var op *net.OpError
	if errors.As(err, &op) {
		return fmt.Sprintf("%s (%s): %v", op.Op, op.Net, op.Err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout: " + err.Error()
	}
	return err.Error()
}
