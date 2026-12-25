package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

func (c *chatScreen) configLines() []string {
	mode := "preview"
	if c.huddle.Lifecycle == "started" {
		mode = "started (model and reasoning adjustable)"
	}
	lines := []string{"Lifecycle: " + c.huddle.Lifecycle, "Configuration: " + mode}
	config := c.huddle.Config
	if config == nil {
		return append(lines, "Configuration unavailable")
	}
	storage := "legacy"
	if config.ProjectUUID != "" {
		storage = "V2 · UUID-linked"
	} else if config.DirectoryKey != "" {
		storage = "V2 · directory-linked"
	}
	lines = append(lines, "Storage: "+storage)
	names := func(values []string) string {
		if len(values) == 0 {
			return "none"
		}
		return strings.Join(values, ", ")
	}
	agentMode := config.Mode
	if agentMode == "" {
		agentMode = "mini"
	}
	prompt := config.SystemPrompt
	skills := names(config.Skills)
	if c.huddle.Lifecycle == "created" && agentMode == "normal" {
		prompt = "AGENTS.md instructions will be loaded at startup"
		if slices.Contains(config.Tools, "read") {
			skills = "discover ~/.agents/skills at startup (server)"
		}
	} else if prompt == "" {
		prompt = "none (no custom prompt)"
	}
	_, model, _ := composerModelParts(config)
	return append(lines,
		"Mode: "+agentMode,
		"Model: "+model,
		"Endpoint: "+config.BaseURL,
		"Working directory: "+config.CWD,
		"Tools: "+names(config.Tools),
		"Skills: "+skills,
		"System prompt: "+prompt,
		"Reasoning: "+config.ThinkingLevel)
}

const (
	huddleSidebarWidth = 30
	huddleSidebarGap   = 2
)

func compactTokens(tokens int64) string {
	switch {
	case tokens >= 1_000_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(tokens)/1_000_000), ".0") + "M"
	case tokens >= 1000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(tokens)/1000), ".0") + "k"
	default:
		return fmt.Sprint(tokens)
	}
}

func (c *chatScreen) visibleContextUsage() *contextUsage {
	u := c.state.ContextUsage
	if c.huddle.Lifecycle == "created" || c.huddle.Lifecycle == "preview" || u == nil || u.ContextWindow <= 0 || u.Tokens < 0 {
		return nil
	}
	return u
}

func contextUsagePercent(u *contextUsage) float64 {
	return 100 * float64(u.Tokens) / float64(u.ContextWindow)
}

func sidebarCWD(cwd string) string {
	rest, ok := strings.CutPrefix(cwd, "/home/")
	if !ok {
		return cwd
	}
	user, path, _ := strings.Cut(rest, "/")
	if user == "" || user == "." || user == ".." {
		return cwd
	}
	return "~/" + path
}

func (c *chatScreen) sessionUsageLabel() string {
	u := c.state.SessionUsage
	if u == nil || c.huddle.Lifecycle == "created" || c.huddle.Lifecycle == "preview" {
		return ""
	}
	label := fmt.Sprintf("↑%s ↓%s", compactTokens(u.Input), compactTokens(u.Output))
	if u.CacheRead != nil && u.Input > 0 && *u.CacheRead >= 0 && *u.CacheRead <= u.Input {
		if u.CacheReadPartial {
			label += " cache≥" + compactTokens(*u.CacheRead)
		} else {
			hit := 100 * float64(*u.CacheRead) / float64(u.Input)
			label += fmt.Sprintf(" %s·%.0f%%", compactTokens(*u.CacheRead), hit)
		}
	}
	return label
}

func (c *chatScreen) huddleSidebar(s *screen, limits []string, fieldRoom, valueWidth int) []string {
	fields := c.sidebarMetadataFields()
	hidden := fields[:max(0, len(fields)-fieldRoom)]
	var rows []string
	appendField := func(label, value string) {
		if slices.Contains(hidden, label) {
			return
		}
		if value == "" {
			value = "—"
		}
		value = ansi.Truncate(plain(value), valueWidth, "…")
		padding := strings.Repeat(" ", valueWidth-ansi.StringWidth(value))
		rows = append(rows, padding+s.metadataValue(value)+" "+s.muted(label))
	}
	var skills string
	if config := c.huddle.Config; config != nil {
		skills = fmt.Sprint(len(config.Skills))
		if c.huddle.Lifecycle == "created" && config.Mode == "normal" && slices.Contains(config.Tools, "read") {
			skills = "pending startup"
		}
	}
	var usage string
	if u := c.visibleContextUsage(); u != nil {
		usage = fmt.Sprintf("~%s / %s", compactTokens(u.Tokens), compactTokens(u.ContextWindow))
		withPercent := fmt.Sprintf("%s (%.0f%%)", usage, contextUsagePercent(u))
		if ansi.StringWidth(withPercent) <= valueWidth {
			usage = withPercent
		}
	}
	appendField("ID", c.huddle.UID)
	if c.huddle.ForkSourceUID != "" {
		appendField("Type", "Fork")
	}
	appendField("Cwd", sidebarCWD(c.huddle.CWD))
	appendField(sidebarSkillsLabel, skills)
	rows = append(rows, limits...)
	appendField("Context", usage)
	return rows
}
