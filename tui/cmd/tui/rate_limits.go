package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type rateLimitWindow struct {
	UsedPercent   float64 `json:"usedPercent"`
	WindowMinutes int     `json:"windowMinutes"`
	ResetAtUnix   int64   `json:"resetAtUnix"`
}

type rateLimits struct {
	Model   string            `json:"model"`
	Windows []rateLimitWindow `json:"windows"`
}

func (c *chatScreen) visibleRateLimits(now time.Time) []rateLimitWindow {
	if c == nil || !c.ready || c.huddle.Config == nil || c.state.RateLimits == nil || c.state.RateLimits.Model != c.huddle.Config.Model {
		return nil
	}
	var visible []rateLimitWindow
	for _, window := range c.state.RateLimits.Windows {
		if window.WindowMinutes > 0 && window.UsedPercent >= 0 && window.UsedPercent <= 100 &&
			(window.ResetAtUnix == 0 || window.ResetAtUnix > now.Unix()) {
			visible = append(visible, window)
		}
	}
	return visible
}

func rateLimitWindowLabel(minutes int) string {
	switch {
	case minutes >= 1000*1440:
		return ">99d"
	case minutes%1440 == 0 || minutes >= 1000*60:
		return fmt.Sprintf("%dd", minutes/1440)
	case minutes%60 == 0 || minutes >= 1000:
		return fmt.Sprintf("%dh", minutes/60)
	default:
		return fmt.Sprintf("%dm", minutes)
	}
}

func rateLimitCountdown(remaining time.Duration) string {
	minutes := int(remaining / time.Minute)
	switch {
	case minutes < 1:
		return "<1m"
	case minutes < 60:
		return fmt.Sprintf("%dm", minutes)
	case minutes < 1440:
		return fmt.Sprintf("%dh%02dm", minutes/60, minutes%60)
	case minutes < 100*1440:
		return fmt.Sprintf("%dd%dh", minutes/1440, minutes/60%24)
	default:
		return ">99d"
	}
}

func (c *chatScreen) sidebarRateLimitRows(s *screen, now time.Time, valueWidth int) []string {
	windows := c.visibleRateLimits(now)
	countdowns := make([]string, len(windows))
	var countdownWidth int
	for i, window := range windows {
		if window.ResetAtUnix != 0 {
			countdowns[i] = rateLimitCountdown(time.Unix(window.ResetAtUnix, 0).Sub(now))
			countdownWidth = max(5, countdownWidth, len(countdowns[i]))
		}
	}
	var fillStyle, trackStyle, partialStyle ansi.Style
	if s.styled {
		trackColor := ansi.RGBColor{R: 55, G: 55, B: 55}
		fillStyle = ansi.NewStyle().ForegroundColor(ansi.RGBColor{R: 148, G: 148, B: 148})
		trackStyle = ansi.NewStyle().BackgroundColor(trackColor)
		partialStyle = fillStyle.BackgroundColor(trackColor)
	}
	const percentWidth = len("100%")
	barRoom := valueWidth - percentWidth
	if countdownWidth > 0 {
		barRoom -= 1 + countdownWidth
	}
	barWidth := clamp(barRoom-1, 0, 10)
	var rows []string
	for i, window := range windows {
		value := fillStyle.Styled(fmt.Sprintf("%3.0f%%", window.UsedPercent))
		if barWidth > 0 {
			const steps = 8
			units := int(math.Round(window.UsedPercent * float64(barWidth*steps) / 100))
			full, partial := units/steps, units%steps
			bar := fillStyle.Styled(strings.Repeat("█", full))
			empty := barWidth - full
			if partial > 0 {
				glyph := [...]string{"", "▏", "▎", "▍", "▌", "▋", "▊", "▉"}[partial]
				if barWidth == 1 {
					glyph = [...]string{"", "▁", "▂", "▃", "▄", "▅", "▆", "▇"}[partial]
				}
				bar += partialStyle.Styled(glyph)
				empty--
			}
			if s.styled {
				bar += trackStyle.Styled(strings.Repeat(" ", empty))
			} else {
				bar += strings.Repeat("░", empty)
			}
			value = bar + " " + value
		}
		if countdownWidth > 0 {
			value += " " + fillStyle.Styled(fmt.Sprintf("%*s", countdownWidth, countdowns[i]))
		}
		label := s.muted(rateLimitWindowLabel(window.WindowMinutes))
		rows = append(rows, strings.Repeat(" ", valueWidth-ansi.StringWidth(value))+value+" "+label)
	}
	return rows
}

func usageLimitStatus(resetAtUnix int64, now time.Time, location *time.Location) string {
	seconds := resetAtUnix - now.Unix()
	if seconds <= 0 {
		return "Usage limit reset · Try again"
	}
	var parts []string
	if hours := seconds / 3600; hours > 0 {
		parts = append(parts, fmt.Sprintf("%dh", hours))
	}
	if minutes := seconds / 60 % 60; minutes > 0 {
		parts = append(parts, fmt.Sprintf("%dm", minutes))
	}
	if secs := seconds % 60; secs > 0 {
		parts = append(parts, fmt.Sprintf("%ds", secs))
	}
	resetAt := time.Unix(resetAtUnix, 0).In(location)
	now = now.In(location)
	layout := "15:04:05 MST"
	if resetAt.YearDay() != now.YearDay() || resetAt.Year() != now.Year() {
		layout = "02 Jan 2006 " + layout
	}
	return "Usage limit reached · Retry in " + strings.Join(parts, " ") + " · Resets at " + resetAt.Format(layout)
}

type usageLimitTick struct{}

func (m *model) syncUsageLimitTick() tea.Cmd {
	now := time.Now()
	if m.usageLimitTickPending || m.chat == nil || m.chat.state.UsageLimitResetAtUnix <= now.Unix() {
		return nil
	}
	m.usageLimitTickPending = true
	delay := now.Truncate(time.Second).Add(time.Second).Sub(now)
	return tea.Tick(delay, func(time.Time) tea.Msg { return usageLimitTick{} })
}

type rateLimitTick struct{}

func (m *model) syncRateLimitTick() tea.Cmd {
	if m.rateLimitTickPending {
		return nil
	}
	now := time.Now()
	var delay time.Duration
	for _, window := range m.chat.visibleRateLimits(now) {
		if window.ResetAtUnix == 0 {
			continue
		}
		remaining := time.Unix(window.ResetAtUnix, 0).Sub(now)
		next := remaining
		if remaining >= time.Minute {
			// Redraw just after the displayed whole minute changes.
			next = remaining%time.Minute + time.Millisecond
		}
		if delay == 0 || next < delay {
			delay = next
		}
	}
	if delay == 0 {
		return nil
	}
	m.rateLimitTickPending = true
	return tea.Tick(delay, func(time.Time) tea.Msg { return rateLimitTick{} })
}
