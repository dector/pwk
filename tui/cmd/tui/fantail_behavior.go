package main

import (
	"math/rand/v2"
	"time"
)

type fantailFrame [fantailRows * 2]string

type fantailTrack uint8

const (
	fantailPoseTrack fantailTrack = iota
	fantailTailTrack
	fantailInactivityTrack
	fantailToolTrack
	fantailTrackCount
)

// A behavior describes a frame and how each independent track changes it.
// A zero delay disables the track. advance returns the next state.
type fantailBehavior interface {
	frame() fantailFrame
	delay(fantailTrack) time.Duration
	advance(fantailTrack) fantailBehavior
}

type fantailTail uint8

const (
	fantailTailRest fantailTail = iota
	fantailTailSingle
	fantailTailDoubleFirst
	fantailTailDoublePause
	fantailTailDoubleLast
)

type fantailIdle struct {
	blinking bool
	tail     fantailTail
}

var fantailRest = fantailFrame{
	"........w.w.",
	".......wdwdw",
	".......ddddw",
	"..hhh..dddw.",
	".hwwhh.ddw..",
	"hhkhhhhdb...",
	".wwhbbbbbb..",
	"..ccccbbbb..",
	"...cccc.....",
	"...o.o......",
}

func (idle fantailIdle) frame() fantailFrame {
	frame := fantailRest
	if idle.blinking {
		frame[5] = "hhddhhhdb..."
	}
	switch idle.tail {
	case fantailTailSingle, fantailTailDoubleFirst, fantailTailDoubleLast:
		frame[0], frame[1], frame[2] = ".......w.w.w", "......wdwdwd", "......dddddw"
	}
	return frame
}

func (idle fantailIdle) delay(track fantailTrack) time.Duration {
	if track == fantailPoseTrack {
		if idle.blinking {
			return 120 * time.Millisecond
		}
		return 5*time.Second + rand.N(4*time.Second)
	}
	switch idle.tail {
	case fantailTailSingle:
		return 160 * time.Millisecond
	case fantailTailDoubleFirst:
		return 140 * time.Millisecond
	case fantailTailDoublePause:
		return 150 * time.Millisecond
	case fantailTailDoubleLast:
		return 130 * time.Millisecond
	default:
		return 18*time.Second + rand.N(12*time.Second)
	}
}

func (idle fantailIdle) advance(track fantailTrack) fantailBehavior {
	if track == fantailPoseTrack {
		idle.blinking = !idle.blinking
		return idle
	}
	switch idle.tail {
	case fantailTailRest:
		// Each tail event is either a single flick or a double, never both.
		if rand.IntN(2) == 0 {
			idle.tail = fantailTailSingle
		} else {
			idle.tail = fantailTailDoubleFirst
		}
	case fantailTailDoubleFirst:
		idle.tail = fantailTailDoublePause
	case fantailTailDoublePause:
		idle.tail = fantailTailDoubleLast
	default:
		idle.tail = fantailTailRest
	}
	return idle
}

type fantailStep struct {
	frame fantailFrame
	delay time.Duration
}

const fantailFullThought = 3 // The last thought-bubble frame, before the bubbles clear.

var fantailThinkingSteps = func() []fantailStep {
	think := fantailRest
	think[2], think[3], think[4] = "..hhh..ddddw", ".hwwhh.dddw.", "hhkhhhhddw.."
	think[5], think[6] = ".wwhhhbdb...", "..cbbbbbbb.."
	one := think
	one[1] = "s......wdwdw"
	two := one
	two[0] = "..s.....w.w."
	three := two
	three[0] = "..s.s...w.w."

	return []fantailStep{
		{think, 500 * time.Millisecond},
		{one, 450 * time.Millisecond},
		{two, 450 * time.Millisecond},
		{three, 700 * time.Millisecond},
		{think, 500 * time.Millisecond},
	}
}()

type fantailSequence struct {
	steps []fantailStep
	index int
	next  fantailBehavior
}

func (seq fantailSequence) frame() fantailFrame {
	return seq.steps[seq.index].frame
}

func (seq fantailSequence) delay(track fantailTrack) time.Duration {
	if track != fantailPoseTrack {
		return 0
	}
	return seq.steps[seq.index].delay
}

func (seq fantailSequence) advance(track fantailTrack) fantailBehavior {
	if track != fantailPoseTrack {
		return seq
	}
	seq.index++
	if seq.index == len(seq.steps) {
		return seq.next
	}
	return seq
}

type fantailHold uint8

const (
	fantailWorkingHold fantailHold = iota
	fantailSleepingHold
)

func (hold fantailHold) frame() fantailFrame {
	if hold == fantailSleepingHold {
		return fantailSleepPose
	}
	return fantailThinkingSteps[1].frame // Head tilt with one blue bubble.
}

func (hold fantailHold) delay(track fantailTrack) time.Duration {
	if track != fantailPoseTrack {
		return 0
	}
	if hold == fantailSleepingHold {
		return 10*time.Second + rand.N(5*time.Second)
	}
	return 4*time.Second + rand.N(3*time.Second)
}

func (hold fantailHold) advance(track fantailTrack) fantailBehavior {
	if track != fantailPoseTrack {
		return hold
	}
	if hold == fantailSleepingHold {
		return fantailSequence{steps: fantailSleepingSteps, next: hold}
	}
	return fantailSequence{steps: fantailThinkingSteps, next: hold}
}

type fantailLoop struct {
	fantailSequence
}

func (loop fantailLoop) advance(track fantailTrack) fantailBehavior {
	if track == fantailPoseTrack {
		loop.index = (loop.index + 1) % len(loop.steps)
	}
	return loop
}

func (activity fantailActivity) behavior() fantailBehavior {
	var steps []fantailStep
	switch activity {
	case fantailReading:
		steps = fantailReadingSteps
	case fantailWriting:
		steps = fantailWritingSteps
	case fantailSearching:
		steps = fantailSearchingSteps
	case fantailConnecting:
		steps = fantailConnectingSteps
	case fantailMagic:
		steps = fantailMagicSteps
	default:
		return fantailWorkingHold
	}
	return fantailLoop{fantailSequence{steps: steps}}
}

var fantailBridge = []fantailStep{{fantailWorkingHold.frame(), 120 * time.Millisecond}}

func (a *fantailAnimation) canSwitchPose() bool {
	switch a.current.(type) {
	case fantailIdle, fantailHold:
		// These poses can wait for seconds, so don't hold up a switch.
		return true
	default:
		return !a.pending[fantailPoseTrack]
	}
}
