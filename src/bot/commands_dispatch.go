package bot

import (
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

func (b *Bot) dispatchBotCommand(cmdName string, p []string) {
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
	case "notefloor", "nf":
		b.noteFloorCmd(p[1:])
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
	case "mapdump":
		r := int32(6)
		if len(p) > 1 {
			if parsed, err := strconv.Atoi(p[1]); err == nil && parsed > 0 {
				if parsed > 12 {
					parsed = 12
				}
				r = int32(parsed)
			}
		}
		b.mu.Lock()
		botPos := b.pos
		b.mu.Unlock()
		feetPos := vec3ToBlockPos(botPos)
		cx, cy, cz := feetPos.X(), feetPos.Y(), feetPos.Z()

		var sb strings.Builder
		fmt.Fprintf(&sb, "Map dump center=(%d, %d, %d) range=-%d..+%d\n", cx, cy, cz, r, r)
		sb.WriteString("Legend: . = air, N = noteblock, x = solid, ? = unknown, = = bot center\n\n")
		var summary []string
		for dy := -r; dy <= r; dy++ {
			y := cy + dy
			nbCount, solidCount := 0, 0
			var layerBuf strings.Builder
			for dz := -r; dz <= r; dz++ {
				z := cz + dz
				for dx := -r; dx <= r; dx++ {
					x := cx + dx
					pos := protocol.BlockPos{x, y, z}
					name, known := b.blockNameAt(pos)
					ch := '?'
					if !known {
						ch = '?'
					} else if name == "" || strings.HasSuffix(strings.ToLower(name), "air") {
						ch = '.'
					} else if name == "noteblock" || name == "note_block" {
						ch = 'N'
						nbCount++
					} else {
						ch = 'x'
						solidCount++
					}
					if dx == 0 && dz == 0 && dy == 0 {
						ch = '='
					}
					layerBuf.WriteRune(ch)
				}
				layerBuf.WriteByte('\n')
			}
			fmt.Fprintf(&sb, "=== Y=%d (noteblocks=%d, solid=%d) ===\n", y, nbCount, solidCount)
			sb.WriteString(layerBuf.String())
			sb.WriteByte('\n')
			if nbCount > 0 || solidCount > 0 {
				summary = append(summary, fmt.Sprintf("Y=%d:%dN/%dx", y, nbCount, solidCount))
			}
		}
		_ = os.MkdirAll("logs", 0755)
		outPath := filepath.Join("logs", fmt.Sprintf("mapdump-%s.txt", time.Now().Format("2006-01-02_15-04-05")))
		if err := os.WriteFile(outPath, []byte(sb.String()), 0644); err != nil {
			b.reply(fmt.Sprintf("[MapDump] Failed to save %s: %v", outPath, err))
			return
		}
		if len(summary) == 0 {
			b.reply(fmt.Sprintf("[MapDump] Saved %s (all air).", outPath))
		} else {
			b.reply(fmt.Sprintf("[MapDump] Saved %s (%s).", outPath, strings.Join(summary, ", ")))
		}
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
