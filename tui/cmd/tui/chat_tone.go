package main

type chatTone string

const (
	toneRaw     chatTone = "raw"
	toneIterate chatTone = "iterate"
	toneTell    chatTone = "tell"
)

func (tone chatTone) valid() bool {
	return tone == toneRaw || tone == toneIterate || tone == toneTell
}

func (c *chatScreen) selectedTone() chatTone {
	if c.toneSelection != "" {
		return c.toneSelection
	}
	return c.activeTone()
}

func (c *chatScreen) activeTone() chatTone {
	if c.state.Tone.valid() {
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

func (tone chatTone) label() string {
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
		return ">" + tone.label() + "<"
	}
	return "(" + tone.label() + ")"
}

func (tone chatTone) waveCells() int { return len(tone.label()) + 2 }
