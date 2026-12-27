package bot

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"math"
	"math/rand/v2"
	"runtime"
	"strconv"
	"strings"
	"time"

	bauth "bebot/src/auth"
	"bebot/src/config"
	netproto "bebot/src/protocol"
	bskin "bebot/src/skin"

	"github.com/df-mc/go-nethernet"
	"github.com/df-mc/go-nethernet/discovery"
	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft"
	mauth "github.com/sandertv/gophertunnel/minecraft/auth"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/login"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// pingServer pings the given Bedrock address via NetherNet (HTTPS / HTTP)
// and parses the server pong.
func pingServer(ctx context.Context, address string) (netproto.ServerPong, string, string, error) {
	netherCtx, netherCancel := context.WithTimeout(ctx, 5*time.Second)
	defer netherCancel()
	n := minecraft.NetherNet{}
	var lastErr error
	for _, scheme := range []string{"https://", "http://"} {
		target := scheme + address
		pongBytes, nErr := n.PingContext(netherCtx, target)
		if nErr == nil {
			if p, err := netproto.ParseServerPong(pongBytes); err == nil {
				return p, "nethernet", target, nil
			} else {
				lastErr = err
			}
		} else {
			lastErr = nErr
		}
	}

	return netproto.ServerPong{}, "", "", fmt.Errorf("ping %s via nethernet failed: %v", address, lastErr)
}

func newDialerLogger() *slog.Logger {
	logLevel := slog.LevelWarn
	if tracePackets {
		logLevel = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(log.Writer(), &slog.HandlerOptions{
		Level: logLevel,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey && a.Value.Kind() == slog.KindTime {
				a.Value = slog.StringValue(a.Value.Time().Format("15:04:05"))
			}
			return a
		},
	}))
}

func (b *Bot) connectLocal(ctx context.Context) error {
	logger := newDialerLogger()
	cfg := discovery.ListenConfig{
		NetworkID: rand.Uint64(),
		Log:       logger,
	}
	d, err := cfg.Listen("0.0.0.0:0")
	if err != nil {
		return fmt.Errorf("lan discovery listen: %w", err)
	}
	defer d.Close()

	log.Println("bebot: discovering local Bedrock world on LAN (port 7551)...")
	var (
		serverData discovery.ServerData
		networkID  uint64
		found      bool
	)

	timeout := time.After(8 * time.Second)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

DiscoveryLoop:
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout:
			break DiscoveryLoop
		case <-ticker.C:
			for id, resp := range d.Responses() {
				if err := serverData.UnmarshalBinary(resp); err == nil {
					networkID = id
					found = true
					break DiscoveryLoop
				}
			}
		}
	}

	if !found {
		return fmt.Errorf("no local Bedrock world found on LAN (make sure your world has Multiplayer & Visible to LAN enabled)")
	}

	log.Printf("bebot: found local world %q by %s (version %s, protocol %d, players %d/%d)\n",
		serverData.LevelName, serverData.ServerName, serverData.Version, serverData.Protocol, serverData.PlayerCount, serverData.MaxPlayerCount)

	botUUID := b.offlineUUID
	if botUUID == uuid.Nil {
		botUUID = bauth.LoadOrGenerateOfflineUUID(b.offlineUUIDPath, b.botName, false)
		b.offlineUUID = botUUID
	}
	b.selfUUID = botUUID
	name := b.botName
	if name == "" {
		name = "Bebot"
	}

	clientData := login.ClientData{
		DeviceOS: protocol.DeviceWin32, DeviceModel: "Windows", DeviceID: login.DeviceIDFormatLowerHexString.Generate(),
		LanguageCode: "en_US", GameVersion: serverData.Version, CurrentInputMode: packet.InputModeMouse,
		DefaultInputMode: packet.InputModeMouse, UIProfile: 0, MaxViewDistance: 16, MemoryTier: 3,
		PlatformType: 2, GraphicsMode: 1, TrustedSkin: true, CompatibleWithClientSideChunkGen: true,
		SelfSignedID: botUUID.String(), ArmSize: "slim", SkinID: "Standard_Alex",
		Nonce: serverData.Nonce,
	}
	if skin, err := bskin.LoadSkinFromConfig(b.cfg.Skin); err != nil {
		log.Println("bebot: skin disabled:", err)
	} else {
		bskin.FillClientDataSkin(&clientData, skin)
	}

	dialer := minecraft.Dialer{
		ErrorLog: logger,
		ClientData: clientData,
		IdentityData: login.IdentityData{
			DisplayName: name,
			Identity:    botUUID.String(),
		},
		Protocol:                   netproto.NewServerProtocol(serverData.Protocol, serverData.Version),
		DisconnectOnUnknownPackets: false,
		DisconnectOnInvalidPackets: false,
		EnableClientCache:          false,
		PacketFunc:                 TracePacket,
		DownloadResourcePack: func(id uuid.UUID, version string, current, total int) bool {
			return false
		},
	}

	log.Println("bebot: stage - connecting via NetherNet LAN...")
	network := minecraft.NetherNet{
		Signaling: d,
		Dialer: nethernet.Dialer{
			Log:                     logger,
			AllowIdentitylessServer: true,
		},
	}

	dialCtx, cancelDial := context.WithTimeout(ctx, 30*time.Second)
	defer cancelDial()
	c, err := dialer.DialContextNetwork(dialCtx, network, strconv.FormatUint(networkID, 10))
	if err != nil {
		return fmt.Errorf("dial local: %s", ExplainError(err))
	}

	log.Println("bebot: stage - login complete; finishing loading screen...")
	b.mu.Lock()
	b.conn = c
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		connToClose := b.conn
		b.conn = nil
		b.mu.Unlock()
		if connToClose != nil {
			_ = connToClose.Close()
		}
		runtime.GC()
	}()

	if err := c.WritePacket(&packet.ServerBoundLoadingScreen{Type: packet.LoadingScreenTypeEnd}); err != nil {
		return fmt.Errorf("finish loading screen: %s", ExplainError(err))
	}
	if err := c.Flush(); err != nil {
		return fmt.Errorf("flush loading screen: %s", ExplainError(err))
	}

	log.Println("bebot: stage - waiting for world spawn...")
	spawnCtx, cancel := context.WithTimeout(ctx, 1*time.Minute)
	defer cancel()
	if err := c.DoSpawnContext(spawnCtx); err != nil {
		return fmt.Errorf("spawn: %s", ExplainError(err))
	}
	log.Println("bebot: stage - world spawn ok")
	b.fireTriggers("join")

	renderDist := b.cfg.RenderDistance()
	_ = c.WritePacket(&packet.RequestChunkRadius{ChunkRadius: renderDist, MaxChunkRadius: uint8(renderDist)})
	b.markPacketReceived()

	b.pos = c.GameData().PlayerPosition
	b.last = b.pos
	b.entityID = c.GameData().EntityRuntimeID
	b.gameMode = c.GameData().PlayerGameMode
	b.tick = uint64(c.GameData().Time)
	b.serverCustomBlocks = c.GameData().CustomBlocks
	b.initAirRuntimeIDs(c.GameData().UseBlockNetworkIDHashes)
	if b.blockRegistry != nil && config.PaletteLoadOn(b.cfg) {
		b.blockRegistry.InitFromGameData(c.GameData().UseBlockNetworkIDHashes, c.GameData().CustomBlocks, b.blockPalettePath)
	}
	b.players = make(map[string]player)
	b.playersByID = make(map[uint64]string)
	b.playersByUniqueID = make(map[int64]string)
	b.waypointGroups = make(map[uuid.UUID]int64)
	b.playerListReady = false
	b.playerEventsAfter = time.Now().Add(2 * time.Second)
	b.mode = modeIdle
	b.lookAtTarget = ""
	b.lookAtPos = nil
	b.mimicPosSet = false
	b.mimicSneaking = false
	b.mimicSwimming = false
	b.sentSneaking = false
	b.itemRequestID = -859
	b.stackPending = make(map[int32]chan uint8)
	b.containerOpen = make(chan struct{}, 1)
	b.containerContent = make(chan struct{}, 1)
	b.containerItems = make(map[byte]protocol.ItemInstance)
	b.containerTileEntities = make(map[protocol.BlockPos]map[string]any)
	b.dynamicContainerItems = make(map[uint32][]protocol.ItemInstance)
	b.containerRuntimeIDUpdated = make(chan uint32, 1)
	b.blockRuntimeIDs = make(map[protocol.BlockPos]uint32)
	b.mineActive = false
	b.mineFaceAccurate = false
	b.mineQueue = nil
	b.mineCurrent = nil
	b.mineStuckTicks = 0
	b.stopDropLoop()
	b.stopNoteFloor()
	b.stopNoteSpam()
	game := c.GameData()
	b.entityUniqueID = game.EntityUniqueID
	b.offlineSayNoOp = game.PlayerPermissions < 2
	b.offlineMeNoOp = false
	b.serverAuthoritativeInventory = game.ServerAuthoritativeInventory
	b.worldTime = game.Time
	b.startGameTime = game.Time
	b.itemNamesByID = make(map[int32]string)
	for _, it := range game.Items {
		b.itemNamesByID[int32(it.RuntimeID)] = it.Name
	}

	log.Printf("bebot: joined local world %q at %.1f %.1f %.1f entity=%d gamemode=%d\n",
		game.WorldName, b.pos.X(), b.pos.Y(), b.pos.Z(), b.entityID, game.PlayerGameMode)
	if b.chunkCache != nil && config.ChunkLoadOn(b.cfg) {
		subPos := protocol.SubChunkPos{
			int32(math.Floor(float64(b.pos.X()))) >> 4,
			int32(math.Floor(float64(b.pos.Y()))) >> 4,
			int32(math.Floor(float64(b.pos.Z()))) >> 4,
		}
		b.chunkCache.Enable(subPos)
		missing := b.chunkCache.MissingOffsets()
		if len(missing) > 0 {
			b.requestSubChunks(subPos, missing)
		}
	}
	b.schedulePostJoinMemoryFree()

	done := make(chan error, 1)
	go func() { done <- b.readPackets(c) }()
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-done:
			b.logDisconnectDiagnostics(err)
			return fmt.Errorf("connection reader: %s", ExplainError(err))
		case <-t.C:
			b.moveTick(c, false)
		}
	}
}

func (b *Bot) connect(ctx context.Context) error {
	if b.local {
		return b.connectLocal(ctx)
	}
	address := fmt.Sprintf("%s:%d", b.cfg.Server.Host, b.cfg.Server.Port)
	log.Printf("bebot: pinging %s...\n", address)
	pong, transport, dialAddress, err := pingServer(ctx, address)
	if err != nil {
		return err
	}
	version := pong.Version
	log.Printf("bebot: server=%s motd=%q protocol=%d version=%s transport=%s players=%d/%d\n", pong.Edition, pong.MOTD, pong.ProtocolID, pong.Version, transport, pong.Players, pong.MaxPlayers)

	offline := strings.EqualFold(strings.TrimSpace(pong.MOTD), "offline") || strings.Contains(strings.ToLower(pong.MOTD), "lobby")
	if offline {
		log.Println("bebot: server is offline (lobby); waiting for it to come online...")
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(5 * time.Second):
			}
			pong, transport, dialAddress, err = pingServer(ctx, address)
			if err != nil {
				log.Printf("bebot:   ping failed: %v (retrying)\n", err)
				continue
			}
			offline = strings.EqualFold(strings.TrimSpace(pong.MOTD), "offline") || strings.Contains(strings.ToLower(pong.MOTD), "lobby")
			log.Printf("bebot:   still offline: motd=%q players=%d/%d\n", pong.MOTD, pong.Players, pong.MaxPlayers)
			if !offline {
				version = pong.Version
				log.Printf("bebot: server is now online: motd=%q version=%s players=%d/%d\n", pong.MOTD, pong.Version, pong.Players, pong.MaxPlayers)
				break
			}
		}
	}
	log.Printf("bebot: connecting to %s via %s using Minecraft %s...\n", dialAddress, transport, version)
	clientData := login.ClientData{
		DeviceOS: protocol.DeviceOrbis, DeviceModel: "playstation_5_emu", DeviceID: login.DeviceID(uuid.NewString()),
		LanguageCode: "en_US", GameVersion: version, CurrentInputMode: packet.InputModeGamePad,
		DefaultInputMode: packet.InputModeGamePad, UIProfile: 0, MaxViewDistance: 16, MemoryTier: 3,
		PlatformType: 2, GraphicsMode: 1, TrustedSkin: true, CompatibleWithClientSideChunkGen: true,
		SelfSignedID: uuid.NewString(), ArmSize: "slim", SkinID: "Standard_Alex",
	}
	if skin, err := bskin.LoadSkinFromConfig(b.cfg.Skin); err != nil {
		log.Println("bebot: skin disabled:", err)
	} else {
		bskin.FillClientDataSkin(&clientData, skin)
		log.Printf("bebot: loaded skin type=%s path=%s (%dx%d)\n", b.cfg.Skin.Type, b.cfg.Skin.Path, clientData.SkinImageWidth, clientData.SkinImageHeight)
	}

	var identityData login.IdentityData
	if b.offline || b.source == nil {
		botUUID := b.offlineUUID
		if botUUID == uuid.Nil {
			botUUID = bauth.LoadOrGenerateOfflineUUID(b.offlineUUIDPath, b.botName, false)
			b.offlineUUID = botUUID
		}
		b.selfUUID = botUUID
		name := b.botName
		if name == "" {
			name = "Bebot"
		}
		identityData = login.IdentityData{
			DisplayName: name,
			Identity:    botUUID.String(),
		}
		clientData.SelfSignedID = botUUID.String()
	}

	logger := newDialerLogger()
	d := minecraft.Dialer{
		ErrorLog:                   logger,
		TokenSource:                b.source,
		IdentityData:               identityData,
		ClientData:                 clientData,
		Protocol:                   netproto.NewServerProtocol(pong.ProtocolID, pong.Version),
		DisconnectOnUnknownPackets: false,
		DisconnectOnInvalidPackets: false,
		EnableClientCache:          false,
		PacketFunc:                 TracePacket,
		DownloadResourcePack: func(id uuid.UUID, version string, current, total int) bool {
			if tracePackets {
				log.Printf("bebot: skipping resource pack %s version %s (%d/%d)\n", id, version, current, total)
			}
			return false
		},
	}

	log.Printf("bebot: stage - %s handshake + login...\n", transport)
	dialCtx, cancelDial := context.WithTimeout(ctx, 5*time.Minute)
	if b.source != nil && b.xblCache != nil {
		dialCtx = mauth.WithXBLTokenCache(dialCtx, b.xblCache)
	}
	defer cancelDial()
	c, err := d.DialContext(dialCtx, transport, dialAddress)
	if err != nil {
		return fmt.Errorf("dial: %s", ExplainError(err))
	}
	if b.source != nil && b.xblCache != nil {
		bauth.SaveXBLCache(b.xstsCachePath, b.xblCache)
	}
	log.Println("bebot: stage - login complete; finishing loading screen...")
	b.mu.Lock()
	b.conn = c
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		connToClose := b.conn
		b.conn = nil
		b.mu.Unlock()
		if connToClose != nil {
			_ = connToClose.Close()
		}
		runtime.GC()
	}()

	if err := c.WritePacket(&packet.ServerBoundLoadingScreen{Type: packet.LoadingScreenTypeEnd}); err != nil {
		return fmt.Errorf("finish loading screen: %s", ExplainError(err))
	}
	if err := c.Flush(); err != nil {
		return fmt.Errorf("flush loading screen: %s", ExplainError(err))
	}

	log.Println("bebot: stage - waiting for world spawn...")
	spawnCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := c.DoSpawnContext(spawnCtx); err != nil {
		return fmt.Errorf("spawn: %s", ExplainError(err))
	}
	log.Println("bebot: stage - world spawn ok")
	b.fireTriggers("join")

	renderDist := b.cfg.RenderDistance()
	_ = c.WritePacket(&packet.RequestChunkRadius{ChunkRadius: renderDist, MaxChunkRadius: uint8(renderDist)})
	b.markPacketReceived()
	log.Printf("bebot: requested updated chunk radius of %d chunks\n", renderDist)
	if tracePackets {
		log.Printf("bebot: server UseBlockNetworkIDHashes = %v (ServerBlockStateChecksum = %d)\n", c.GameData().UseBlockNetworkIDHashes, c.GameData().ServerBlockStateChecksum)
	}

	b.pos = c.GameData().PlayerPosition
	b.last = b.pos
	b.entityID = c.GameData().EntityRuntimeID
	if id, err := uuid.Parse(c.IdentityData().Identity); err == nil {
		b.selfUUID = id
	}
	b.gameMode = c.GameData().PlayerGameMode
	b.tick = uint64(c.GameData().Time)
	b.serverCustomBlocks = c.GameData().CustomBlocks
	b.initAirRuntimeIDs(c.GameData().UseBlockNetworkIDHashes)
	if b.blockRegistry != nil && config.PaletteLoadOn(b.cfg) {
		b.blockRegistry.InitFromGameData(c.GameData().UseBlockNetworkIDHashes, c.GameData().CustomBlocks, b.blockPalettePath)
	}
	b.players = make(map[string]player)
	b.playersByID = make(map[uint64]string)
	b.playersByUniqueID = make(map[int64]string)
	b.waypointGroups = make(map[uuid.UUID]int64)
	b.playerListReady = false
	b.playerEventsAfter = time.Now().Add(2 * time.Second)
	b.mode = modeIdle
	b.lookAtTarget = ""
	b.lookAtPos = nil
	b.mimicPosSet = false
	b.mimicSneaking = false
	b.mimicSwimming = false
	b.sentSneaking = false
	b.itemRequestID = -859
	b.stackPending = make(map[int32]chan uint8)
	b.containerOpen = make(chan struct{}, 1)
	b.containerContent = make(chan struct{}, 1)
	b.containerItems = make(map[byte]protocol.ItemInstance)
	b.containerTileEntities = make(map[protocol.BlockPos]map[string]any)
	b.dynamicContainerItems = make(map[uint32][]protocol.ItemInstance)
	b.containerRuntimeIDUpdated = make(chan uint32, 1)
	b.blockRuntimeIDs = make(map[protocol.BlockPos]uint32)
	b.mineActive = false
	b.mineFaceAccurate = false
	b.mineQueue = nil
	b.mineCurrent = nil
	b.mineStuckTicks = 0
	b.stopDropLoop()
	b.stopNoteFloor()
	b.stopNoteSpam()
	game := c.GameData()
	b.entityUniqueID = game.EntityUniqueID
	b.offlineSayNoOp = game.PlayerPermissions < 2
	b.offlineMeNoOp = false
	b.serverAuthoritativeInventory = game.ServerAuthoritativeInventory
	b.worldTime = game.Time
	b.startGameTime = game.Time
	b.itemNamesByID = make(map[int32]string)
	for _, it := range game.Items {
		b.itemNamesByID[int32(it.RuntimeID)] = it.Name
	}
	var daylightCycle bool
	for _, gr := range game.GameRules {
		if strings.EqualFold(gr.Name, "dodaylightcycle") {
			if v, ok := gr.Value.(bool); ok {
				daylightCycle = v
			}
		}
	}
	log.Printf("bebot: world time: startGameTime=%d dayCycleLockTime=%d doDaylightCycle=%v\n", game.Time, game.DayCycleLockTime, daylightCycle)
	log.Printf("bebot: joined %s at %.1f %.1f %.1f entity=%d gamemode=%d dimension=%d seed=%d\n", address, b.pos.X(), b.pos.Y(), b.pos.Z(), b.entityID, game.PlayerGameMode, game.Dimension, game.WorldSeed)
	if b.chunkCache != nil && config.ChunkLoadOn(b.cfg) {
		subPos := protocol.SubChunkPos{
			int32(math.Floor(float64(b.pos.X()))) >> 4,
			int32(math.Floor(float64(b.pos.Y()))) >> 4,
			int32(math.Floor(float64(b.pos.Z()))) >> 4,
		}
		b.chunkCache.Enable(subPos)
		missing := b.chunkCache.MissingOffsets()
		if len(missing) > 0 {
			b.requestSubChunks(subPos, missing)
		}
	}
	b.schedulePostJoinMemoryFree()
	log.Printf("bebot: movement settings rewind=%d server-authoritative-block-breaking=%v server-authoritative-inventory=%v interactions-disabled=%v chunk-radius=%d\n", game.PlayerMovementSettings.RewindHistorySize, game.PlayerMovementSettings.ServerAuthoritativeBlockBreaking, game.ServerAuthoritativeInventory, game.DisablePlayerInteractions, game.ChunkRadius)
	done := make(chan error, 1)
	go func() { done <- b.readPackets(c) }()
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-done:
			b.logDisconnectDiagnostics(err)
			return fmt.Errorf("connection reader: %s", ExplainError(err))
		case <-t.C:
			b.moveTick(c, false)
		}
	}
}

// schedulePostJoinMemoryFree waits for initial chunk/spawn allocations to settle, then trims OS memory.
func (b *Bot) schedulePostJoinMemoryFree() {
	if config.FreeMemAfterJoinOn(b.cfg) {
		go func() {
			time.Sleep(4 * time.Second)
			b.mu.Lock()
			conn := b.conn
			b.mu.Unlock()
			if conn == nil {
				return
			}
			b.TrimMemory()
		}()
	}
}


func (b *Bot) scheduleReconnect() {
	go func() {
		time.Sleep(500 * time.Millisecond)
		b.mu.Lock()
		b.reconnectDelay = config.BaseReconnectDelay(b.cfg)
		c := b.conn
		b.mu.Unlock()
		if c != nil {
			_ = c.Close()
		}
	}()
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

func (b *Bot) debugDumpPacketInventoryOn() bool {
	b.mu.Lock()
	on := config.DebugDumpPacketInventoryOn(b.cfg)
	b.mu.Unlock()
	return on
}
