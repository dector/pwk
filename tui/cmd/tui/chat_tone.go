package main

type chatTone string

const (
	toneRaw     chatTone = "raw"
	toneIterate chatTone = "iterate"
)

func (c *chatScreen) selectedTone() chatTone {
	if c.toneSelection != "" {
		return c.toneSelection
	}
	return c.activeTone()
}

func (c *chatScreen) activeTone() chatTone {
	if c.state.Tone == toneIterate {
		return toneIterate
	}
	return toneRaw
}

func (c *chatScreen) toggleTone() {
	next := toneIterate
	if c.selectedTone() == toneIterate {
		next = toneRaw
	}
	if next == c.activeTone() && (c.pending == nil || c.pending.Tone == "" || c.pending.Tone == next) {
		c.toneSelection = ""
		return
	}
	c.toneSelection = next
}

func (tone chatTone) label() string {
	if tone == toneIterate {
		return "ITERATE"
	}
	return "RAW"
}

func (c *chatScreen) toneBadge() string {
	tone := c.selectedTone()
	if tone != c.activeTone() {
		return ">" + tone.label() + "<"
	}
	return "(" + tone.label() + ")"
}

func (tone chatTone) waveCells() int { return len(tone.label()) + 2 }
