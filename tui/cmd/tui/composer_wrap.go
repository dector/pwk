package main

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

func (c *chatScreen) wrappedDraftViewport(screenWidth, minRows, maxRows int, boxed bool) (v composerViewport) {
	v.boxed, v.softWrap = boxed, true
	width := v.wrapWidth(screenWidth)
	if width-ansi.StringWidth(softWrapMarker) >= 2 {
		v.wrapMarker = softWrapMarker
	}
	// i can insert literal tabs. Keep their byte offsets without rendering
	// terminal tab stops in the regular composer.
	v.wrapDraft(strings.ReplaceAll(c.draft, "\t", " "), width)
	c.positionDraftViewport(&v, c.draftCursorByte(), minRows, maxRows)
	return v
}

func (v composerViewport) wrapWidth(screenWidth int) int {
	// Box padding or the final unboxed cell holds the cursor after a full row.
	_, width := v.inputGeometry(screenWidth, !v.boxed && screenWidth > 1)
	return width
}

func (v *composerViewport) wrapDraft(draft string, width int) {
	markerWidth := ansi.StringWidth(v.wrapMarker)
	start := 0
	for line := range strings.SplitSeq(draft, "\n") {
		row := composerLine{start: start}
		limit, used, offset, rowStart := width, 0, 0, 0
		for offset < len(line) {
			cluster, cells := ansi.FirstGraphemeCluster(line[offset:], ansi.GraphemeWidth)
			if used+cells > limit && offset > rowStart {
				row.text = line[rowStart:offset]
				v.lines = append(v.lines, row)
				row = composerLine{start: start + offset, continuation: true}
				limit, used, rowStart = width-markerWidth, 0, offset
			}
			offset += len(cluster)
			used += cells
		}
		row.text = line[rowStart:]
		v.lines = append(v.lines, row)
		start += len(line) + 1
	}
}

func (m model) moveWrappedDraftCursor(delta int) {
	c := m.chat
	_, v := m.chatLayout()
	c.composerManualScroll = false
	index := v.cursorRow + delta
	if index < 0 || index >= len(v.lines) {
		return
	}
	current, target := v.lines[v.cursorRow], v.lines[index]
	column := min(v.wrapWidth(m.width), ansi.StringWidth(v.lineMarker(current)+current.text[:v.cursorColumn])) - ansi.StringWidth(v.lineMarker(target))
	continues := v.rowContinues(index)
	offset := 0
	for offset < len(target.text) {
		cluster, cells := ansi.FirstGraphemeCluster(target.text[offset:], ansi.GraphemeWidth)
		next := offset + len(cluster)
		if cells > column || (next == len(target.text) && continues) {
			break
		}
		column -= cells
		offset = next
	}
	c.cursor = utf8.RuneCountInString(c.draft[:target.start+offset])
	c.composerWrapEnd = false
}

func (m model) moveWrappedDraftEdge(end bool) {
	c := m.chat
	_, v := m.chatLayout()
	line := v.lines[v.cursorRow]
	offset := line.start
	c.composerWrapEnd = false
	if end {
		offset += len(line.text)
		c.composerWrapEnd = v.rowContinues(v.cursorRow)
	}
	c.cursor = utf8.RuneCountInString(c.draft[:offset])
	c.composerManualScroll = false
}

func (m model) leaveWrappedDraftEnd() bool {
	c := m.chat
	if !c.composerWrapEnd {
		return false
	}
	_, v := m.chatLayout()
	c.composerWrapEnd = false
	if !v.rowContinues(v.cursorRow) || v.cursorColumn != len(v.lines[v.cursorRow].text) {
		return false
	}
	// Both sides of a soft wrap share the same position in the draft.
	c.composerManualScroll = false
	return true
}

func (v composerViewport) rowContinues(index int) bool {
	return index+1 < len(v.lines) && v.lines[index+1].continuation
}

func (v composerViewport) lineMarker(line composerLine) string {
	if line.continuation {
		return v.wrapMarker
	}
	return ""
}
