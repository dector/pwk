package main

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

type startupPreview struct {
	Instructions []struct {
		Path  string `json:"path"`
		Lines int    `json:"lines"`
	} `json:"instructions"`
	SkillsPath        string   `json:"skillsPath"`
	SkillsCount       int      `json:"skillsCount"`
	SkillNames        []string `json:"skillNames"`
	SkillPromptLines  *int     `json:"skillPromptLines"`
	InstructionsError bool     `json:"instructionsError"`
	SkillsError       bool     `json:"skillsError"`
}

func (m model) startupLines(s *screen, width int) []string {
	c := m.chat
	var lines []string
	const valueColumn = len("AGENTS.md:") + 2
	paint := func(text string, color ansi.RGBColor) string {
		if !s.styled || text == "" {
			return text
		}
		return ansi.NewStyle().ForegroundColor(color).Styled(text)
	}
	quiet := func(value string) string { return s.muted(plain(value)) }
	toolColor := ansi.RGBColor{R: 105, G: 209, B: 224}
	reasonColor := ansi.RGBColor{R: 190, G: 158, B: 247}
	appendWrapped := func(prefix string, indent int, value string) {
		for _, row := range strings.Split(ansi.Wrap(value, width-indent, "/"), "\n") {
			lines = append(lines, prefix+row)
			prefix = strings.Repeat(" ", indent)
		}
	}
	appendRow := func(label, value string) {
		label += ":"
		name := paint(label, composerGold)
		if value == "" || width < valueColumn+12 {
			if value != "" {
				name += " " + value
			}
			appendWrapped("", 0, name)
			return
		}
		appendWrapped(name+strings.Repeat(" ", valueColumn-len(label)), valueColumn, value)
	}
	itemIndent := valueColumn
	if width < valueColumn+12 {
		itemIndent = min(2, width-1)
	}
	appendItem := func(path, count string) {
		appendWrapped(strings.Repeat(" ", itemIndent), itemIndent, plain(path)+quiet(" · "+count))
	}
	coloredNames := func(values []string) string {
		names := make([]string, 0, len(values))
		for _, name := range values {
			names = append(names, paint(plain(name), toolColor))
		}
		return strings.Join(names, ", ")
	}
	valueOrDash := func(value string) string {
		if value == "" {
			return quiet("—")
		}
		return plain(value)
	}

	cwd, tools, model := c.huddle.CWD, quiet("—"), quiet("—")
	if config := c.huddle.Config; config != nil {
		if config.CWD != "" {
			cwd = config.CWD
		}
		tools = quiet("None")
		if len(config.Tools) != 0 {
			tools = coloredNames(config.Tools)
		}
		if config.Model != "" {
			model = plain(config.Model)
			if config.Provider != "" {
				model = plain(config.Provider) + "/" + model
			}
			if config.ThinkingLevel != "" {
				model += quiet(" · ") + paint(plain(config.ThinkingLevel), reasonColor)
			}
		}
	}
	var server string
	if u, err := url.Parse(m.serverURL); err == nil {
		u.User = nil
		server = u.String()
	}
	if config := c.huddle.Config; config != nil && config.ProjectName != "" {
		appendRow("Project", valueOrDash(config.ProjectName))
	}
	appendRow("Server", valueOrDash(server))
	appendRow("Cwd", valueOrDash(cwd))
	appendRow("Tools", tools)
	lines = append(lines, "")

	preview := c.startup
	switch {
	case preview == nil || preview.SkillsError:
		appendRow("Skills", quiet("Unavailable"))
	case preview.SkillsPath == "":
		appendRow("Skills", quiet("None"))
	default:
		appendRow("Skills", "")
		count := fmt.Sprintf("%d found", preview.SkillsCount)
		if preview.SkillPromptLines != nil {
			count += fmt.Sprintf(" · %d prompt lines", *preview.SkillPromptLines)
		}
		appendItem(preview.SkillsPath, count)
		if len(preview.SkillNames) > 0 {
			indent := min(itemIndent+2, max(itemIndent, width-12))
			appendWrapped(strings.Repeat(" ", indent), indent, coloredNames(preview.SkillNames))
		}
	}
	switch {
	case preview == nil || preview.InstructionsError:
		appendRow("AGENTS.md", quiet("Unavailable"))
	case len(preview.Instructions) == 0:
		appendRow("AGENTS.md", quiet("None"))
	default:
		appendRow("AGENTS.md", "")
		for _, file := range preview.Instructions {
			unit := "lines"
			if file.Lines == 1 {
				unit = "line"
			}
			appendItem(file.Path, fmt.Sprintf("%d %s", file.Lines, unit))
		}
	}
	lines = append(lines, "")
	appendRow("Model", model)
	return lines
}
