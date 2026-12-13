package main

import (
	"strings"

	"charm.land/glamour/v2"
	glamouransi "charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
	"github.com/charmbracelet/x/ansi"
)

type markdownEntry struct {
	content string
	lines   []string
}

// Keep only the current rendering of each message, not every streaming revision.
type markdownCache struct {
	width        int
	styled       bool
	messageCount int
	renderer     *glamour.TermRenderer
	entries      map[int]markdownEntry
}

func (c *markdownCache) prepare(width int, styled bool, messageCount int) {
	c.prepareStyle(width, styled, messageCount, nil)
}

func (c *markdownCache) prepareStyle(width int, styled bool, messageCount int, customize func(*glamouransi.StyleConfig)) {
	width = max(1, width)
	if c.entries == nil || c.width != width || c.styled != styled {
		*c = markdownCache{width: width, styled: styled, entries: make(map[int]markdownEntry)}
		style := styles.DarkStyleConfig
		if !styled {
			style = styles.ASCIIStyleConfig
		} else if customize != nil {
			customize(&style)
		}
		// No terminal queries, outer padding, or syntax-highlighting work.
		zero := uint(0)
		style.Document.Margin = &zero
		style.Document.BlockPrefix = ""
		style.Document.BlockSuffix = ""
		style.CodeBlock.Chroma = nil
		style.CodeBlock.Theme = ""
		c.renderer, _ = glamour.NewTermRenderer(
			glamour.WithStyles(style),
			glamour.WithWordWrap(width),
		)
	}
	for index := messageCount; index < c.messageCount; index++ {
		delete(c.entries, index)
	}
	c.messageCount = messageCount
}

func (c *markdownCache) startHint(width int, styled bool) string {
	const hint = "Send a prompt to start"
	c.prepareStyle(len(hint), styled, 1, func(style *glamouransi.StyleConfig) {
		blue, bold := "#6b98ff", true
		style.Document.Color = &blue
		style.Code.StylePrimitive = glamouransi.StylePrimitive{Color: &blue, Bold: &bold}
	})
	line := strings.TrimSpace(strings.Join(c.render(0, hint), " "))
	line = ansi.Truncate(line, width, "…")
	return strings.Repeat(" ", max(0, (width-ansi.StringWidth(line))/2)) + line
}

func (c *markdownCache) render(index int, content string) []string {
	if entry, ok := c.entries[index]; ok && entry.content == content {
		return entry.lines
	}
	// Sanitize remote text before adding locally generated ANSI styling.
	parts := strings.Split(content, "\n")
	for i := range parts {
		parts[i] = plain(parts[i])
	}
	text := strings.Join(parts, "\n")
	if c.renderer != nil {
		if rendered, err := c.renderer.Render(text); err == nil {
			text = strings.Trim(rendered, "\n")
		}
	}
	if !c.styled {
		text = ansi.Strip(text)
	}
	wrapped := ansi.Hardwrap(text, c.width, true)
	lines := strings.Split(isolateStyledLines(wrapped), "\n")
	// The transcript owns spacing between blocks. Keep only interior markdown gaps.
	isBlank := func(line string) bool { return strings.TrimSpace(ansi.Strip(line)) == "" }
	for len(lines) > 0 && isBlank(lines[0]) {
		lines = lines[1:]
	}
	for len(lines) > 0 && isBlank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	c.entries[index] = markdownEntry{content: content, lines: lines}
	return lines
}
