package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/dector/kdly"
)

type promptTemplate struct {
	canonicalID string
	text        string
	description string
}

type promptTemplates map[string]promptTemplate

const (
	templateActivationMarker = "@@"
	templateSearchMarker     = "@/"
)

var templateIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

func loadPromptTemplates() (promptTemplates, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("locate pwk templates: %w", err)
	}
	path := filepath.Join(dir, "pwk", "templates.kdl")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	templates, err := parsePromptTemplates(string(data))
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return templates, nil
}

func parsePromptTemplates(data string) (promptTemplates, error) {
	doc, err := kdly.NewParser().Parse(data)
	if err != nil {
		return nil, err
	}
	templates := make(promptTemplates, len(doc.Nodes))
	for _, node := range doc.Nodes {
		if node.Name != "template" || len(node.Properties) != 0 || !hasSingleString(node) ||
			!templateIDPattern.MatchString(node.Arguments[0].Value) {
			return nil, fmt.Errorf("expected a template with one lowercase ID (letters, digits, hyphens or underscores)")
		}
		id := node.Arguments[0].Value
		template := promptTemplate{canonicalID: id}
		names := []string{id}
		var hasText, hasDescription bool
		for _, child := range node.Children {
			if !hasSingleString(child) || len(child.Properties) != 0 || len(child.Children) != 0 {
				return nil, fmt.Errorf("template %q: expected %s to contain one string", id, child.Name)
			}
			switch child.Name {
			case "alias":
				alias := child.Arguments[0].Value
				if !templateIDPattern.MatchString(alias) {
					return nil, fmt.Errorf("template %q: invalid alias %q (must follow the same rules as an ID)", id, alias)
				}
				names = append(names, alias)
			case "text":
				if hasText {
					return nil, fmt.Errorf("template %q: duplicate text", id)
				}
				template.text, hasText = composerInputText(child.Arguments[0].Value), true
			case "description":
				if hasDescription {
					return nil, fmt.Errorf("template %q: duplicate description", id)
				}
				template.description, hasDescription = child.Arguments[0].Value, true
			default:
				return nil, fmt.Errorf("template %q: unknown field %q", id, child.Name)
			}
		}
		if strings.TrimSpace(template.text) == "" {
			return nil, fmt.Errorf("template %q: expected non-empty text", id)
		}
		for _, name := range names {
			if existing, ok := templates[name]; ok {
				return nil, fmt.Errorf("template %q: ID or alias %q already used by template %q", id, name, existing.canonicalID)
			}
			templates[name] = template
		}
	}
	return templates, nil
}

func hasSingleString(node kdly.Node) bool {
	return len(node.Arguments) == 1 && node.Arguments[0].Type == kdly.ValueTypeString
}

func (templates promptTemplates) exact(draft string) (promptTemplate, bool) {
	id, ok := strings.CutPrefix(strings.TrimSpace(draft), templateActivationMarker)
	if !ok || strings.ContainsAny(draft, "\r\n") {
		return promptTemplate{}, false
	}
	template, found := templates[id]
	return template, found
}

func (templates promptTemplates) hint(draft string) string {
	if strings.ContainsAny(draft, "\r\n") {
		return ""
	}
	draft = strings.TrimSpace(draft)
	query, fuzzy := strings.CutPrefix(draft, templateSearchMarker)
	if fuzzy {
		query = strings.ToLower(strings.Join(strings.Fields(query), ""))
	} else if prefix, ok := strings.CutPrefix(draft, templateActivationMarker); ok {
		query = prefix
	} else {
		return ""
	}
	type match struct {
		id   string
		rank int
	}
	var matches []match
	for id := range templates {
		switch {
		case id == query:
			matches = append(matches, match{id, 0})
		case strings.HasPrefix(id, query):
			matches = append(matches, match{id, 1})
		case fuzzy && strings.Contains(id, query):
			matches = append(matches, match{id, 2})
		case fuzzy && templateSubsequence(id, query):
			matches = append(matches, match{id, 3})
		}
	}
	slices.SortFunc(matches, func(a, b match) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		if fuzzy {
			aCanonical := a.id == templates[a.id].canonicalID
			bCanonical := b.id == templates[b.id].canonicalID
			if aCanonical != bCanonical {
				if aCanonical {
					return -1
				}
				return 1
			}
		}
		return strings.Compare(a.id, b.id)
	})
	if fuzzy {
		// The sorted order lets us keep only the best-matching name for each template.
		seen := make(map[string]bool)
		unique := matches[:0]
		for _, match := range matches {
			id := templates[match.id].canonicalID
			if !seen[id] {
				seen[id] = true
				unique = append(unique, match)
				if len(unique) == 5 {
					break
				}
			}
		}
		matches = unique
	}
	if len(matches) == 1 {
		id := matches[0].id
		if description := strings.TrimSpace(plain(templates[id].description)); description != "" {
			return templateActivationMarker + id + " — " + description
		}
	}
	if fuzzy && len(matches) == 0 {
		return "No matching templates"
	}
	var labels []string
	for _, match := range matches {
		labels = append(labels, templateActivationMarker+match.id)
	}
	return strings.Join(labels, " ")
}

func templateSubsequence(id, query string) bool {
	for i := 0; i < len(id) && query != ""; i++ {
		if id[i] == query[0] {
			query = query[1:]
		}
	}
	return query == ""
}

func (m model) invokeTemplate(key string) bool {
	c := m.chat
	draft := strings.TrimLeftFunc(c.draft, unicode.IsSpace)
	if strings.HasPrefix(draft, templateSearchMarker) {
		return true
	}
	if !strings.HasPrefix(draft, templateActivationMarker) {
		return false
	}
	if template, ok := m.templates.exact(c.draft); ok {
		if key == "enter" {
			c.replaceDraft(template.text)
			c.notice = ""
		} else {
			c.notice = "Press Enter to expand the template. Draft kept."
		}
	} else {
		c.notice = "Enter a complete template ID. Draft kept."
	}
	return true
}
