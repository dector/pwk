package main

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

var timelineNumberStyle = ansi.NewStyle().ForegroundColor(composerGold)
var timelineMarkBackground = ansi.RGBColor{R: 47, G: 62, B: 92}
var timelineMarkedStyle = ansi.NewStyle().BackgroundColor(timelineMarkBackground).
	ForegroundColor(ansi.RGBColor{R: 215, G: 225, B: 245})
var timelineFocusedMarkedStyle = ansi.NewStyle().BackgroundColor(timelineMarkBackground).ForegroundColor(composerGold)

const timelineCopyNoticeDuration = 2 * time.Second

type timelineCopyExpired struct{ deadline time.Time }

type timelineMessageActions struct {
	chatMessage
	words      []vocabularyPair
	vocabulary *vocabularyDialog
}

func openTimeline(m *model) tea.Cmd {
	c := m.chat
	c.palette = nil
	c.closeQueue()
	if !c.timeline {
		c.timeline, c.timelineSelection, c.timelineScroll = true, 0, 0
		c.timelineMarked = nil
	}
	return nil
}

func (m model) updateTimelineKey(key tea.KeyPressMsg) tea.Cmd {
	c := m.chat
	pressed := key.Keystroke()
	if action := c.timelineAction; action != nil {
		if action.vocabulary != nil {
			return action.updateVocabulary(key)
		}
		if !key.IsRepeat {
			switch pressed {
			case "esc":
				c.timelineAction = nil
			case "y":
				return c.copyTimelineText(c.timelineAction.Content)
			case "Y", "shift+y", "shift+Y":
				var texts []string
				for message := range c.timelineMarkedMessages {
					texts = append(texts, message.Content)
				}
				if len(texts) > 1 {
					return c.copyTimelineText(strings.Join(texts, "\n\n"))
				}
			case "f":
				return m.startFork()
			case "v":
				if len(action.words) > 0 {
					action.vocabulary = &vocabularyDialog{pairs: action.words}
					return action.vocabulary.run(nil)
				}
			}
		}
		return nil
	}
	var delta int
	switch pressed {
	case "esc":
		if !key.IsRepeat {
			c.timeline = false
			c.timelineMarked = nil
		}
		return nil
	case "enter", "space", "c":
		if key.IsRepeat || (pressed == "enter" && c.forking != nil) {
			return nil
		}
	case "up":
		c.timelineScroll--
		return nil
	case "down":
		c.timelineScroll++
		return nil
	case "j":
		delta = 1
	case "k":
		delta = -1
	case "J", "shift+j", "shift+J":
		delta = 5
	case "K", "shift+k", "shift+K":
		delta = -5
	default:
		return nil
	}
	if c.timelineSelection == 0 && delta > 0 {
		return nil
	}
	room, composer := m.chatLayout()
	width := max(1, m.width)
	if m.sidebarVisible(room) {
		width -= m.chatSidebarLayout(room, composer, true).width + huddleSidebarGap
	}
	c.markdown.prepare(width, terminalStylesEnabled(), len(c.state.Messages))
	count := c.timelineMessageCount()
	if pressed == "enter" || pressed == "space" || pressed == "c" {
		selected := c.timelineSelected(count)
		for i, message := range c.visibleTranscriptMessages {
			if !c.timelineMessage(i, message) {
				continue
			}
			selected--
			if selected == 0 {
				if pressed == "c" {
					if message.Role == "user" && message.AttemptStatus != "" {
						if c.collapsedAttempts[message.ID] {
							delete(c.collapsedAttempts, message.ID)
						} else {
							if c.collapsedAttempts == nil {
								c.collapsedAttempts = make(map[string]bool)
							}
							c.collapsedAttempts[message.ID] = true
						}
						c.timelineSelection, c.timelineScroll = c.timelineSelected(count), 0
					}
				} else if pressed == "enter" {
					action := &timelineMessageActions{chatMessage: message}
					if message.Role == "assistant" {
						action.words = parseVocabulary(message.Content)
					}
					c.timelineAction = action
				} else if c.timelineIsMarked(i, message) {
					delete(c.timelineMarked, i)
				} else {
					if c.timelineMarked == nil {
						c.timelineMarked = make(map[int]followAnchor)
					}
					c.timelineMarked[i] = followAnchor{message.ID, message.Timestamp}
				}
				break
			}
		}
		return nil
	}
	selected := min(count, max(1, c.timelineSelected(count)+delta))
	if selected == count {
		selected = 0
	}
	if c.timelineSelection != selected {
		c.timelineSelection, c.timelineScroll = selected, 0
	}
	return nil
}

func (c *chatScreen) copyTimelineText(text string) tea.Cmd {
	c.timelineAction = nil
	deadline := time.Now().Add(timelineCopyNoticeDuration)
	c.timelineCopiedUntil = deadline
	return tea.Batch(tea.SetClipboard(text), tea.Tick(time.Until(deadline), func(time.Time) tea.Msg {
		return timelineCopyExpired{deadline}
	}))
}

func (c *chatScreen) timelineIsMarked(index int, message chatMessage) bool {
	mark, ok := c.timelineMarked[index]
	if !ok || mark.timestamp != message.Timestamp {
		return false
	}
	// A streaming reply keeps its timestamp when its temporary ID is replaced.
	return mark.id == message.ID || mark.timestamp != 0 && message.Role == "assistant" &&
		strings.HasPrefix(mark.id, "stream:") && !strings.HasPrefix(message.ID, "stream:")
}

func (c *chatScreen) timelineMarkedMessages(yield func(chatMessage) bool) {
	if len(c.timelineMarked) == 0 {
		return
	}
	for i, message := range c.visibleTranscriptMessages {
		if c.timelineIsMarked(i, message) && c.timelineMessage(i, message) && !yield(message) {
			return
		}
	}
}

func (c *chatScreen) timelineSelected(count int) int {
	if c.timelineSelection == 0 {
		return count
	}
	return min(c.timelineSelection, count)
}

func (c *chatScreen) timelineMessageCount() int {
	count := 0
	for index, message := range c.visibleTranscriptMessages {
		if c.timelineMessage(index, message) {
			count++
		}
	}
	return count
}

func (c *chatScreen) timelineMessage(index int, message chatMessage) bool {
	return message.Role == "user" || (message.Role == "assistant" && strings.TrimSpace(message.Content) != "" &&
		len(c.markdown.render(index, message.Content)) > 0)
}

func (m model) renderTimelineDialog(s *screen, background string) string {
	action := m.chat.timelineAction
	if action.vocabulary != nil {
		return action.vocabulary.render(s, m.height, background)
	}
	width, height := min(s.width, 32), max(1, m.height)
	boxed := width >= 8 && height >= 4
	inner, capacity := width, height
	var rows []string
	if boxed {
		inner -= 4
		capacity -= 2
		rows = append(rows, s.accent("╭"+strings.Repeat("─", width-2)+"╮"))
	}
	row := func(label, hotkey string) {
		labelWidth := inner
		if hotkey != "" {
			if inner < 3 {
				label, hotkey = hotkey, ""
			} else {
				labelWidth -= 2 // One column each for the gap and hotkey.
			}
		}
		label = ansi.Truncate(label, labelWidth, "…")
		text := label + strings.Repeat(" ", inner-ansi.StringWidth(label)-ansi.StringWidth(hotkey)) + hotkey
		if boxed {
			text = s.accent("│") + " " + text + " " + s.accent("│")
		}
		rows = append(rows, text)
	}
	canFork := m.chat.canForkTimelineMessage()
	marked := 0
	for range m.chat.timelineMarkedMessages {
		marked++
		if marked == 2 {
			break
		}
	}
	canCopyAll := marked > 1
	actions := 1
	if canCopyAll {
		actions++
	}
	if canFork {
		actions++
	}
	showVocabulary := action.Role == "assistant"
	if showVocabulary {
		actions++
	}
	if capacity >= actions+2 {
		row(s.bold("Message actions"), "")
	}
	row("Copy", s.accent("y"))
	nextAction := 2
	if canCopyAll && capacity >= nextAction {
		row("Copy All", s.accent("Y"))
		nextAction++
	}
	if canFork && capacity >= nextAction {
		if m.chat.forking != nil {
			row("Forking…", "")
		} else {
			row("Fork", s.accent("f"))
		}
		nextAction++
	}
	if showVocabulary && capacity >= nextAction {
		if len(action.words) > 0 {
			row("Vocabulary", s.accent("v"))
		} else {
			row(s.muted("Vocabulary (unavailable)"), s.muted("v"))
		}
	}
	if capacity > actions {
		row(s.muted("Esc Close"), "")
	}
	if boxed {
		rows = append(rows, s.accent("╰"+strings.Repeat("─", width-2)+"╯"))
	}
	popup := lipgloss.NewLayer(strings.Join(rows, "\n")).X((s.width - width) / 2).Y((height - len(rows)) / 2).Z(1)
	return lipgloss.NewCompositor(lipgloss.NewLayer(background), popup).Render()
}
