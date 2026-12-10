package fantail

import (
	"iter"
	"math/rand/v2"
	"time"

	tea "charm.land/bubbletea/v2"
)

const (
	Width             = 12
	Rows              = 5
	fantailYawnAfter  = 3 * time.Minute
	fantailSleepAfter = 5 * time.Minute
)

type Tick struct {
	track fantailTrack
	done  <-chan struct{}
}

type HatchState uint8

const (
	Unhatched HatchState = iota
	HatchPending
	Hatched
)

type Animation struct {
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

func (a Animation) behavior() fantailBehavior {
	if a.current == nil {
		return fantailIdle{}
	}
	return a.current
}

func (a *Animation) stop() {
	if a.done != nil {
		close(a.done)
	}
	a.current, a.done = nil, nil
	a.sleeping, a.working, a.reacting, a.hatching = false, false, false, false
	a.pending = [fantailTrackCount]bool{}
}

func (a *Animation) start(behavior fantailBehavior) {
	a.stop()
	a.current = behavior
}

func (a *Animation) Advance(tick Tick) {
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

func (a *Animation) queue(track fantailTrack, delay time.Duration) tea.Cmd {
	if delay <= 0 {
		return nil
	}
	if a.done == nil {
		a.done = make(chan struct{})
	}
	a.pending[track] = true
	tick := Tick{track: track, done: a.done}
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

// Reset stops animation while the bird is disabled or no chat is open.
func (a *Animation) Reset() {
	a.stop()
	a.idleSince, a.flyAt, a.yawned = time.Time{}, time.Time{}, false
	a.tool, a.pausedReaction, a.reactions = fantailTool{}, nil, nil
}

func (a *Animation) SetFinishedWhileBlurred(finished bool) {
	a.finishedWhileBlurred = finished
}

// ViewState is the chat context that affects the bird's current pose.
type ViewState struct {
	Hatch          HatchState
	WaitingToHatch bool
	Busy           bool
	Blurred        bool
}

type Update struct {
	ViewState
	ChatChanged bool
	WasBusy     bool
	Revision    uint64
	Tools       iter.Seq[ToolCall] // Newest message first; consumed only when activity needs refreshing.
	CanPerch    func() bool
}

func (a *Animation) Sync(u Update) (HatchState, tea.Cmd) {
	if u.ChatChanged {
		a.stop()
		a.finishedWhileBlurred = false
		a.idleSince = time.Time{}
		a.tool, a.pausedReaction, a.reactions = fantailTool{}, nil, nil
	}
	hatchedNow := a.hatching && a.current == nil
	if hatchedNow {
		u.Hatch = Hatched
		a.hatching = false
	}
	if u.Hatch == Unhatched && u.WaitingToHatch {
		a.stop()
		a.idleSince = time.Time{}
		return u.Hatch, nil
	}
	if u.Hatch == HatchPending {
		return u.Hatch, a.syncHatching(u.Blurred, u.CanPerch)
	}
	busy := u.Busy
	now := time.Now()
	if busy {
		a.idleSince, a.flyAt = time.Time{}, time.Time{}
		if !u.WasBusy && !a.reacting {
			a.stop()
		}
		if hatchedNow || !u.WasBusy || u.ChatChanged || a.toolRevision != u.Revision {
			a.syncTool(u.Tools, now)
			a.toolRevision = u.Revision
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
	if u.Blurred {
		keepSleeping := a.sleeping && !busy
		a.stop()
		if keepSleeping {
			a.current, a.sleeping = fantailSleepingHold, true
		}
		return u.Hatch, nil
	}
	if !u.CanPerch() {
		a.stop()
		return u.Hatch, nil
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
	return u.Hatch, tea.Batch(cmds[:]...)
}

func (a *Animation) syncHatching(blurred bool, canPerch func() bool) tea.Cmd {
	if perch := canPerch(); blurred || !perch {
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

func (a *Animation) syncWorkPose(activity fantailActivity) {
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

func (a *Animation) playReaction(steps []fantailStep) {
	var next fantailBehavior = fantailSequence{steps: steps}
	if a.working {
		next = fantailSequence{steps: fantailBridge, next: next}
	}
	a.start(next)
	a.reacting = true
}

func (a *Animation) playIdleClip(steps []fantailStep) {
	a.start(fantailSequence{steps: steps, next: fantailIdle{}})
}

func (a *Animation) syncIdlePose(now time.Time) time.Time {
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
