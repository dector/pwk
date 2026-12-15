package main

import (
	"slices"

	"github.com/dector/pwk/api"
)

type chatTone = pwkapi.ChatTone

const (
	toneRaw      = pwkapi.ToneRaw
	toneIterate  = pwkapi.ToneIterate
	toneTell     = pwkapi.ToneTell
	toneAskMe    = pwkapi.ToneAskMe
	toneAskMeMk2 = pwkapi.ToneAskMeMk2
)

var (
	primaryTones   = []chatTone{toneRaw, toneIterate, toneTell}
	secondaryTones = []chatTone{toneAskMe, toneAskMeMk2}
)

func validTone(tone chatTone) bool {
	return slices.Contains(primaryTones, tone) || slices.Contains(secondaryTones, tone)
}

func (c *chatScreen) selectedTone() chatTone {
	if c.toneSelection != "" {
		return c.toneSelection
	}
	return c.activeTone()
}

func (c *chatScreen) activeTone() chatTone {
	if validTone(c.state.Tone) {
		return c.state.Tone
	}
	return toneRaw
}

func (c *chatScreen) cycleTone(tones []chatTone) {
	current := slices.Index(tones, c.selectedTone())
	next := tones[(current+1)%len(tones)]
	if next == c.activeTone() && (c.pending == nil || c.pending.Tone == "" || c.pending.Tone == next) {
		c.toneSelection = ""
		return
	}
	c.toneSelection = next
}

func toneLabel(tone chatTone) string {
	switch tone {
	case toneIterate:
		return "ITERATE"
	case toneTell:
		return "TELL"
	case toneAskMe:
		return "ASKME"
	case toneAskMeMk2:
		return "ASKME-mk2"
	default:
		return "RAW"
	}
}

func (c *chatScreen) toneBadge() string {
	tone := c.selectedTone()
	if tone != c.activeTone() {
		return ">" + toneLabel(tone) + "<"
	}
	return "(" + toneLabel(tone) + ")"
}
