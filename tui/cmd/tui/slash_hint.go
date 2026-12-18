package main

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func (c *chatScreen) commandHintVisible() bool {
	return len(c.commands) > 0 && c.composerHintVisible() &&
		strings.HasPrefix(strings.TrimLeftFunc(c.draft, unicode.IsSpace), "/")
}

func (c *chatScreen) composerHintVisible() bool {
	return !c.timeline && !c.composerListOpen() &&
		!c.showInfo && !c.showHelp && !c.showTools && !c.sidebarFocused && !c.vimNormalMode &&
		c.cursor == utf8.RuneCountInString(c.draft)
}

func slashCommandHint(draft string, commands []helpCommand) string {
	if strings.ContainsAny(draft, "\r\n") {
		return ""
	}
	draft = strings.TrimLeftFunc(draft, unicode.IsSpace)
	if !strings.HasPrefix(draft, "/") {
		return ""
	}
	typed := strings.Fields(draft)
	var prefix string
	if last, _ := utf8.DecodeLastRuneInString(draft); !unicode.IsSpace(last) {
		prefix = typed[len(typed)-1]
		typed = typed[:len(typed)-1]
	}

	var matches []string
	var description string
	for _, command := range commands {
		usage := strings.Fields(command.Command)
		if len(usage) <= len(typed) || !matchesSlashUsage(typed, usage) {
			continue
		}
		for _, choice := range slashUsageChoices(usage[len(typed)]) {
			if strings.HasPrefix(choice, prefix) && !slices.Contains(matches, choice) {
				matches = append(matches, choice)
				description = command.Description
			}
		}
	}
	if len(typed) == 0 && len(matches) == 1 && description != "" {
		return matches[0] + " — " + description
	}
	return strings.Join(matches, " ")
}

func matchesSlashUsage(typed, usage []string) bool {
	for i, word := range typed {
		if !slices.Contains(slashUsageChoices(usage[i]), word) {
			return false
		}
	}
	return true
}

func slashUsageChoices(word string) []string {
	if strings.HasPrefix(word, "<") && strings.HasSuffix(word, ">") {
		// Usage marks fixed alternatives as <a|b> and free values as <name>.
		if !strings.Contains(word, "|") {
			return nil
		}
		return strings.Split(word[1:len(word)-1], "|")
	}
	return []string{word}
}
