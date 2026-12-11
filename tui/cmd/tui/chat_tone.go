package main

import "github.com/dector/pwk/api"

type chatTone = pwkapi.ChatTone

const (
	toneRaw     = pwkapi.ToneRaw
	toneIterate = pwkapi.ToneIterate
	toneTell    = pwkapi.ToneTell
)

func validTone(tone chatTone) bool {
	return tone == toneRaw || tone == toneIterate || tone == toneTell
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

func (c *chatScreen) cycleTone() {
	next := toneIterate
	switch c.selectedTone() {
	case toneIterate:
		next = toneTell
	case toneTell:
		next = toneRaw
	}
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

func toneWaveCells(tone chatTone) int { return len(toneLabel(tone)) + 2 }
