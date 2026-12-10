package main

import (
	"image/color"
	"math/rand/v2"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

const (
	fantailWidth      = 12
	fantailRows       = 5
	fantailYawnAfter  = 3 * time.Minute
	fantailSleepAfter = 5 * time.Minute
)

type fantailTick struct {
	track fantailTrack
	done  <-chan struct{}
}

type fantailHatchState uint8

const (
	fantailUnhatched fantailHatchState = iota
	fantailHatchPending
	fantailHatched
)

func (c *chatScreen) fantailWaitingToHatch() bool {
	// The lifecycle update can arrive before the acknowledgment of our /start.
	return c.fantailHatch == fantailUnhatched && (c.huddle.Lifecycle == "created" ||
		c.pending != nil && c.pending.startsHuddle)
}

type fantailAnimation struct {
	current fantailBehavior
	pending [fantailTrackCount]bool
	done    chan struct{}

	hatching             bool
	finishedWhileBlurred bool
	idleSince            time.Time
	yawned               bool
	sleeping             bool
	flyAt                time.Time
	lastFly              time.Time

	tool           fantailTool
	toolRevision   uint64
	pausedReaction fantailBehavior
	working        bool
	activity       fantailActivity
	reacting       bool
	reactions      [][]fantailStep
	greeted        map[string]bool
}

var fantailPalette = map[byte]ansi.RGBColor{
	'w': {R: 245, G: 231, B: 205},
	'd': {R: 83, G: 75, B: 79},
	'h': {R: 108, G: 91, B: 83},
	'b': {R: 150, G: 112, B: 82},
	'c': {R: 226, G: 179, B: 119},
	'k': {R: 15, G: 13, B: 16},
	'o': {R: 230, G: 151, B: 59},
	's': {R: 128, G: 187, B: 220},
	'a': {R: 186, G: 195, B: 205},
	'g': {R: 142, G: 204, B: 139},
	'p': {R: 248, G: 157, B: 181},
	'r': {R: 242, G: 116, B: 116},
	'u': {R: 81, G: 163, B: 232},
	'v': {R: 175, G: 139, B: 232},
	'y': {R: 255, G: 215, B: 105},
}

func (a fantailAnimation) behavior() fantailBehavior {
	if a.current == nil {
		return fantailIdle{}
	}
	return a.current
}

func (m model) fantailFits(composer composerViewport) bool {
	c := m.chat
	return c.composerSize != composerMax && composer.boxed && composer.y >= fantailRows && m.width >= sidebarMinimumWidth &&
		!c.showInfo && !c.showHelp && !c.showTools
}

func (m model) perchFantail(content string, composer composerViewport, sidebarVisible bool) string {
	// Shift the art down by one pixel so only the feet enter the border row.
	const perchRows = fantailRows + 1
	top := composer.y - fantailRows
	left := m.width - fantailWidth
	if sidebarVisible {
		width := m.sidebarWidth()
		sidebarLeft := m.width - width
		left = sidebarLeft + 2*width/3 - fantailWidth/2
	}
	lines := strings.Split(content, "\n")
	buffer := uv.NewScreenBuffer(m.width, perchRows)
	buffer.Method = ansi.GraphemeWidth
	uv.NewStyledString(strings.Join(lines[top:top+perchRows], "\n")).Draw(buffer, buffer.Bounds())

	frame := m.fantail.behavior().frame()
	switch {
	case m.chat.fantailWaitingToHatch(), m.chat.fantailHatch == fantailHatchPending && !m.fantail.hatching:
		frame = fantailHatchingSteps[0].frame
	case m.terminalBlurred && m.chat.composerBusy():
		frame = fantailThinkingSteps[fantailFullThought].frame
	case m.terminalBlurred && m.fantail.finishedWhileBlurred:
		frame = fantailBalancingPose
	}
	// Only feet may interrupt the wire; keep books, resting poses, and labels clear of it.
	shift := 1
	for x := range fantailWidth {
		pixel := frame[len(frame)-1][x]
		if pixel != '.' && (pixel != 'o' || buffer.CellAt(left+x, fantailRows).Content != "━") {
			shift = 0
			break
		}
	}
	var pixels [2 * perchRows]string
	blank := strings.Repeat(".", fantailWidth)
	for i := range pixels {
		pixels[i] = blank
	}
	copy(pixels[shift:], frame[:])
	for y := range fantailRows + shift {
		for x := range fantailWidth {
			upper, lower := pixels[2*y][x], pixels[2*y+1][x]
			if upper == '.' && lower == '.' {
				continue
			}
			col := left + x
			cell := fantailPixelCell(upper, lower, buffer.CellAt(col, y).Style.Bg, fantailPalette)
			buffer.SetCell(col, y, &cell)
		}
		lines[top+y] = buffer.Line(y).Render()
	}
	return strings.Join(lines, "\n")
}

// fantailPixelCell draws two vertical pixels into one terminal cell.
func fantailPixelCell(upper, lower byte, background color.Color, palette map[byte]ansi.RGBColor) uv.Cell {
	cell := uv.Cell{Width: 1}
	cell.Style.Bg = background
	switch {
	case upper == '.':
		cell.Content, cell.Style.Fg = "▄", palette[lower]
	case lower == '.':
		cell.Content, cell.Style.Fg = "▀", palette[upper]
	case upper == lower:
		cell.Content, cell.Style.Fg = "█", palette[upper]
	default:
		cell.Content = "▀"
		cell.Style.Fg, cell.Style.Bg = palette[upper], palette[lower]
	}
	return cell
}

func (a *fantailAnimation) stop() {
	if a.done != nil {
		close(a.done)
	}
	a.current, a.done = nil, nil
	a.sleeping, a.working, a.reacting, a.hatching = false, false, false, false
	a.pending = [fantailTrackCount]bool{}
}

func (a *fantailAnimation) start(behavior fantailBehavior) {
	a.stop()
	a.current = behavior
}

func (a *fantailAnimation) advance(tick fantailTick) {
	if tick.done != a.done || !a.pending[tick.track] {
		return
	}
	a.pending[tick.track] = false
	if tick.track != fantailPoseTrack && tick.track != fantailTailTrack {
		return
	}
	if idle, ok := a.behavior().(fantailIdle); tick.track == fantailPoseTrack && ok && !idle.blinking && rand.IntN(100) == 0 {
		a.playIdleClip(fantailSneezingSteps)
		return
	}
	a.current = a.behavior().advance(tick.track)
	if a.current == nil {
		a.reacting = false
	}
}

func (a *fantailAnimation) queue(track fantailTrack, delay time.Duration) tea.Cmd {
	if delay <= 0 {
		return nil
	}
	if a.done == nil {
		a.done = make(chan struct{})
	}
	a.pending[track] = true
	tick := fantailTick{track: track, done: a.done}
	return func() tea.Msg {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
			return tick
		case <-tick.done:
			return nil
		}
	}
}

func (m *model) syncFantail(previousChat *chatScreen, wasBusy bool) tea.Cmd {
	a := &m.fantail
	if !m.fantailEnabled || m.chat == nil {
		a.stop()
		a.idleSince, a.flyAt, a.yawned = time.Time{}, time.Time{}, false
		a.tool, a.pausedReaction, a.reactions = fantailTool{}, nil, nil
		return nil
	}
	if m.chat != previousChat {
		a.stop()
		a.finishedWhileBlurred = false
		a.idleSince = time.Time{}
		a.tool, a.pausedReaction, a.reactions = fantailTool{}, nil, nil
	}
	hatchedNow := a.hatching && a.current == nil
	if hatchedNow {
		m.chat.fantailHatch = fantailHatched
		a.hatching = false
	}
	if m.chat.fantailWaitingToHatch() {
		a.stop()
		a.idleSince = time.Time{}
		return nil
	}
	if m.chat.fantailHatch == fantailHatchPending {
		return m.syncFantailHatching()
	}
	busy := m.chat.composerBusy()
	now := time.Now()
	if busy {
		a.idleSince, a.flyAt = time.Time{}, time.Time{}
		if !wasBusy && !a.reacting {
			a.stop()
		}
		if hatchedNow || !wasBusy || m.chat != previousChat || a.toolRevision != m.chat.revision {
			a.syncTool(m.chat.state, now)
			a.toolRevision = m.chat.revision
		}
	} else {
		a.tool = fantailTool{}
		if a.idleSince.IsZero() {
			a.idleSince, a.yawned = now, false
			a.flyAt = now.Add(time.Minute + rand.N(time.Minute))
			if cooldown := a.lastFly.Add(5 * time.Minute); cooldown.After(a.flyAt) {
				a.flyAt = cooldown
			}
		}
	}

	// Keep the inactivity clock, but run no timers while unfocused or hidden.
	if m.terminalBlurred {
		keepSleeping := a.sleeping && !busy
		a.stop()
		if keepSleeping {
			a.current, a.sleeping = fantailSleepingHold, true
		}
		return nil
	}
	room, composer := m.chatLayout()
	if _, perch := m.chatSidebarFooter(room, composer, m.sidebarVisible(room)); !perch {
		a.stop()
		return nil
	}

	activity := a.tool.activity
	var toolAt time.Time
	if activity != fantailThinking && activity != fantailMagic && now.Sub(a.tool.since) < fantailToolDelay {
		toolAt = a.tool.since.Add(fantailToolDelay)
		activity = fantailThinking
	}
	var deadline time.Time
	switch {
	case busy && activity == fantailMagic:
		a.syncWorkPose(activity)
	case a.reacting:
		// Let one-shots finish, then re-evaluate the live agent activity.
	case a.pausedReaction != nil && a.canSwitchPose():
		a.start(a.pausedReaction)
		a.pausedReaction, a.reacting = nil, true
	case len(a.reactions) != 0 && a.canSwitchPose():
		steps := a.reactions[0]
		a.reactions = a.reactions[1:]
		a.playReaction(steps)
	case busy:
		a.syncWorkPose(activity)
	case a.working && !a.canSwitchPose():
		// Finish the visible frame before falling back to idle.
	case !busy:
		if a.working {
			a.stop()
		}
		deadline = a.syncIdlePose(now)
	}

	var cmds [fantailTrackCount]tea.Cmd
	for _, track := range []fantailTrack{fantailPoseTrack, fantailTailTrack} {
		if !a.pending[track] {
			cmds[track] = a.queue(track, a.behavior().delay(track))
		}
	}
	if !deadline.IsZero() && !a.pending[fantailInactivityTrack] {
		cmds[fantailInactivityTrack] = a.queue(fantailInactivityTrack, deadline.Sub(now))
	}
	if !toolAt.IsZero() && !a.pending[fantailToolTrack] {
		cmds[fantailToolTrack] = a.queue(fantailToolTrack, toolAt.Sub(now))
	}
	return tea.Batch(cmds[:]...)
}

func (m *model) syncFantailHatching() tea.Cmd {
	a := &m.fantail
	room, composer := m.chatLayout()
	if _, perch := m.chatSidebarFooter(room, composer, m.sidebarVisible(room)); m.terminalBlurred || !perch {
		a.stop()
		return nil
	}
	if !a.hatching {
		a.start(fantailSequence{steps: fantailHatchingSteps})
		a.hatching = true
	}
	if a.pending[fantailPoseTrack] {
		return nil
	}
	return a.queue(fantailPoseTrack, a.current.delay(fantailPoseTrack))
}

func (a *fantailAnimation) syncWorkPose(activity fantailActivity) {
	if (a.working && a.activity == activity) || !a.canSwitchPose() {
		return
	}
	if a.reacting {
		// Only magic interrupts a reaction. Resume it after the commit.
		a.pausedReaction = a.current
	}
	next := activity.behavior()
	if a.working && a.activity != fantailMagic && activity != fantailMagic {
		next = fantailSequence{steps: fantailBridge, next: next}
	}
	a.start(next)
	a.working, a.activity = true, activity
}

func (a *fantailAnimation) playReaction(steps []fantailStep) {
	var next fantailBehavior = fantailSequence{steps: steps}
	if a.working {
		next = fantailSequence{steps: fantailBridge, next: next}
	}
	a.start(next)
	a.reacting = true
}

func (a *fantailAnimation) playIdleClip(steps []fantailStep) {
	a.start(fantailSequence{steps: steps, next: fantailIdle{}})
}

func (a *fantailAnimation) syncIdlePose(now time.Time) time.Time {
	yawnAt := a.idleSince.Add(fantailYawnAfter)
	sleepAt := a.idleSince.Add(fantailSleepAfter)
	switch {
	case !now.Before(sleepAt):
		if !a.sleeping {
			a.start(fantailSleepingHold)
			a.sleeping = true
		}
		return time.Time{}
	case !now.Before(yawnAt):
		if !a.yawned {
			a.playIdleClip(fantailYawningSteps)
			a.yawned = true
			return time.Time{}
		}
		return sleepAt
	case !a.flyAt.IsZero() && a.flyAt.Before(yawnAt):
		if now.Before(a.flyAt) {
			return a.flyAt
		}
		a.flyAt, a.lastFly = time.Time{}, now
		a.playIdleClip(fantailCatchingFlySteps)
		return time.Time{}
	default:
		return yawnAt
	}
}
