package main

import (
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

func TestExpandKDLV2MultilineTemplate(t *testing.T) {
	templates, err := parsePromptTemplates(`template "review" {
    text """
        Review the proposed change.

          Lead with bugs and regressions.
        Finish with a résumé.
        """
    description "Review a code change"
}
`)
	if err != nil {
		t.Fatal(err)
	}
	if got := templates["review"].description; got != "Review a code change" {
		t.Fatalf("description = %q", got)
	}

	c := &chatScreen{draft: "@@review", cursor: len("@@review")}
	m := model{chat: c, templates: templates}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	want := "Review the proposed change.\n\n  Lead with bugs and regressions.\nFinish with a résumé."
	if c.draft != want || c.cursor != utf8.RuneCountInString(want) {
		t.Fatalf("expanded draft = %q, cursor = %d; want %q with cursor at end", c.draft, c.cursor, want)
	}
	if cmd != nil || c.pending != nil {
		t.Fatal("expanding a template must not send it")
	}
}
