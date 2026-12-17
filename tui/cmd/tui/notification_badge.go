package main

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	notificationBell               = "\U000f009a" // nf-md-bell
	notificationBadgeShakeInterval = 10 * time.Second
	notificationBadgeShakeStep     = 60 * time.Millisecond
	notificationBadgeShakeCount    = 3
)

type notificationBadgeTick time.Time

var notificationBadgeShakeOffsets = [...]int{0, -1, 1}

func (m model) notificationBadgeCount() int {
	c := m.chat
	if c == nil || m.statusDisconnected {
		return 0
	}
	count := len(m.localHuddleAttention)
	if m.localHuddleAttention[c.huddle.UID] {
		count--
	}
	return count
}

// The badge belongs to the chat screen, not to full-screen tools or history.
func (m model) notificationBadge() string {
	c := m.chat
	if m.height < 3 || c == nil || m.blackout.active || m.gitloom != nil && m.gitloom.child != nil ||
		c.runLog != nil || c.draftReview != nil || c.subHuddlePeek() != nil {
		return ""
	}
	count := m.notificationBadgeCount()
	if count == 0 {
		return ""
	}
	label := " " + notificationBell + " " + strconv.Itoa(count) + " "
	if ansi.StringWidth(label) > m.width {
		return ""
	}
	return label
}

func (m model) overlayNotificationBadge(content string) string {
	label := m.notificationBadge()
	if label == "" {
		return content
	}
	space := m.width - ansi.StringWidth(label)
	left := space / 2
	if !m.terminalBlurred && space >= 2 {
		left += notificationBadgeShakeOffsets[m.chat.notificationBadgeFrame%len(notificationBadgeShakeOffsets)]
	}
	if terminalStylesEnabled() {
		background := ansi.RGBColor{R: 43, G: 79, B: 132}
		if m.terminalBlurred {
			background = ansi.RGBColor{R: 36, G: 61, B: 98}
		}
		label = ansi.NewStyle(1).BackgroundColor(background).
			ForegroundColor(ansi.RGBColor{R: 244, G: 247, B: 252}).Styled(label)
	}
	// Composite only the top row so the rest of the view stays untouched.
	first, rest, newline := strings.Cut(content, "\n")
	badge := lipgloss.NewLayer(label).X(left).Z(1)
	layers := lipgloss.NewCompositor(lipgloss.NewLayer(first), badge)
	row := lipgloss.NewCanvas(m.width, 1).Compose(layers).Render()
	if newline {
		return row + "\n" + rest
	}
	return row
}

func (m model) syncNotificationBadge() tea.Cmd {
	c := m.chat
	if c == nil {
		return nil
	}
	label := m.notificationBadge()
	if m.terminalBlurred || label == "" || m.width-ansi.StringWidth(label) < 2 {
		c.notificationBadgeFrame = 0
		c.notificationBadgeNext = time.Time{}
		return nil
	}
	if !c.notificationBadgeNext.IsZero() {
		return nil
	}
	return c.scheduleNotificationBadgeTick(notificationBadgeShakeInterval)
}

func (c *chatScreen) scheduleNotificationBadgeTick(delay time.Duration) tea.Cmd {
	c.notificationBadgeNext = time.Now().Add(delay)
	tick := notificationBadgeTick(c.notificationBadgeNext)
	return tea.Tick(delay, func(time.Time) tea.Msg { return tick })
}

func (m model) updateNotificationBadge(msg notificationBadgeTick) tea.Cmd {
	c := m.chat
	if c == nil || c.notificationBadgeNext != time.Time(msg) || c.notificationBadgeNext.IsZero() {
		return nil
	}
	const frames = notificationBadgeShakeCount * len(notificationBadgeShakeOffsets)
	c.notificationBadgeFrame++
	if c.notificationBadgeFrame == frames {
		c.notificationBadgeFrame = 0
		return c.scheduleNotificationBadgeTick(notificationBadgeShakeInterval - time.Duration(frames-1)*notificationBadgeShakeStep)
	}
	return c.scheduleNotificationBadgeTick(notificationBadgeShakeStep)
}
