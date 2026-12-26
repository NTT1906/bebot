package bot

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

type eventTrigger struct {
	id       int
	event    string // "join", "lowhealth", "playernear", "interval"
	interval time.Duration
	lastRun  time.Time
	command  string
}

const triggerEventCooldown = 15 * time.Second

// triggerCmd handles:
//
//	trigger add <join|lowhealth|playernear|interval <sec>> <command...>
//	trigger list | trigger remove <id> | trigger clear
func (b *Bot) triggerCmd(args []string) {
	if len(args) == 0 || strings.EqualFold(args[0], "list") {
		b.mu.Lock()
		list := append([]eventTrigger(nil), b.triggers...)
		b.mu.Unlock()
		if len(list) == 0 {
			b.reply("[Triggers] No triggers configured. Usage: trigger add <join|lowhealth|playernear|interval <sec>> <cmd>")
			return
		}
		var parts []string
		for _, tr := range list {
			ev := tr.event
			if tr.event == "interval" {
				ev = fmt.Sprintf("interval(%ds)", int(tr.interval.Seconds()))
			}
			parts = append(parts, fmt.Sprintf("#%d [%s] -> %s", tr.id, ev, tr.command))
		}
		b.reply("[Triggers] " + strings.Join(parts, " | "))
		return
	}

	sub := strings.ToLower(args[0])
	switch sub {
	case "clear":
		b.mu.Lock()
		b.triggers = nil
		b.mu.Unlock()
		b.reply("[Triggers] Cleared all triggers.")
		return
	case "remove", "rm", "del":
		if len(args) < 2 {
			b.reply("Usage: trigger remove <id>")
			return
		}
		id, err := strconv.Atoi(args[1])
		if err != nil {
			b.reply("Usage: trigger remove <id>")
			return
		}
		b.mu.Lock()
		filtered := make([]eventTrigger, 0, len(b.triggers))
		removed := false
		for _, tr := range b.triggers {
			if tr.id == id {
				removed = true
				continue
			}
			filtered = append(filtered, tr)
		}
		b.triggers = filtered
		b.mu.Unlock()
		if removed {
			b.reply(fmt.Sprintf("[Triggers] Removed #%d.", id))
		} else {
			b.reply(fmt.Sprintf("[Triggers] #%d not found.", id))
		}
		return
	case "add":
		args = args[1:]
	}

	if len(args) < 2 {
		b.reply("Usage: trigger add <join|lowhealth|playernear|interval <sec>> <command...>")
		return
	}
	ev := strings.ToLower(args[0])
	var interval time.Duration
	var cmd string
	switch ev {
	case "join", "lowhealth", "playernear":
		cmd = strings.Join(args[1:], " ")
	case "interval", "timer", "every":
		if len(args) < 3 {
			b.reply("Usage: trigger add interval <seconds> <command...>")
			return
		}
		sec, err := strconv.Atoi(args[1])
		if err != nil || sec < 1 {
			b.reply("Interval must be >= 1 second.")
			return
		}
		ev = "interval"
		interval = time.Duration(sec) * time.Second
		cmd = strings.Join(args[2:], " ")
	default:
		b.reply(fmt.Sprintf("[Triggers] Unknown event %q (valid: join, lowhealth, playernear, interval <sec>).", ev))
		return
	}

	b.mu.Lock()
	b.nextTriggerID++
	id := b.nextTriggerID
	b.triggers = append(b.triggers, eventTrigger{
		id:       id,
		event:    ev,
		interval: interval,
		command:  cmd,
	})
	b.mu.Unlock()

	evLabel := ev
	if ev == "interval" {
		evLabel = fmt.Sprintf("interval(%ds)", int(interval.Seconds()))
	}
	b.reply(fmt.Sprintf("[Triggers] Added #%d [%s] -> %s", id, evLabel, cmd))
}

func (b *Bot) fireTriggers(event string) {
	now := time.Now()
	b.mu.Lock()
	var toRun []string
	for i := range b.triggers {
		tr := &b.triggers[i]
		if tr.event != event {
			continue
		}
		if event != "join" && !tr.lastRun.IsZero() && now.Sub(tr.lastRun) < triggerEventCooldown {
			continue
		}
		tr.lastRun = now
		toRun = append(toRun, tr.command)
	}
	b.mu.Unlock()

	for _, cmd := range toRun {
		go b.commandInternal(cmd, true)
	}
}

func (b *Bot) tickTriggers() {
	now := time.Now()
	b.mu.Lock()
	if b.conn == nil || len(b.triggers) == 0 {
		b.mu.Unlock()
		return
	}
	var toRun []string
	playerNear := false
	hasPlayerNearTrig := false
	for _, tr := range b.triggers {
		if tr.event == "playernear" {
			hasPlayerNearTrig = true
			break
		}
	}
	if hasPlayerNearTrig {
		for _, pl := range b.players {
			if !pl.online || !pl.hasLocation {
				continue
			}
			dx := float64(pl.position.X() - b.pos.X())
			dy := float64(pl.position.Y() - b.pos.Y())
			dz := float64(pl.position.Z() - b.pos.Z())
			if math.Sqrt(dx*dx+dy*dy+dz*dz) <= 8.0 {
				playerNear = true
				break
			}
		}
	}

	for i := range b.triggers {
		tr := &b.triggers[i]
		switch tr.event {
		case "interval":
			if tr.lastRun.IsZero() {
				tr.lastRun = now
				continue
			}
			if now.Sub(tr.lastRun) >= tr.interval {
				tr.lastRun = now
				toRun = append(toRun, tr.command)
			}
		case "playernear":
			if playerNear && (tr.lastRun.IsZero() || now.Sub(tr.lastRun) >= triggerEventCooldown) {
				tr.lastRun = now
				toRun = append(toRun, tr.command)
			}
		}
	}
	b.mu.Unlock()

	for _, cmd := range toRun {
		go b.commandInternal(cmd, true)
	}
}
