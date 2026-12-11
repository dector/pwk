package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/dector/pwk-api"
)

func TestChatToolSummaryFollowsSnapshot(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}
	c := &chatScreen{conn: &pwkapi.ChatConn{}}
	m := model{chat: c, width: 70, height: 24}
	const path = "internal/pages/styles/components_next.templ"
	for i, tc := range []struct{ status, marker string }{
		{"running", "·"},
		{"succeeded", "✓"},
		{"failed", "✗"},
	} {
		kind := "update"
		if i == 0 {
			kind = "snapshot"
		}
		var state chatState
		data := `{"messages":[{"role":"assistant","toolCalls":[{"id":"call","name":"write","status":"` + tc.status + `","arguments":{"path":"` + path + `","content":"file body"}}]}]}`
		if err := json.Unmarshal([]byte(data), &state); err != nil {
			t.Fatal(err)
		}
		m.Update(socketEvent{event: serverEvent{Type: kind, Revision: uint64(i), State: state}})
		view := m.chatView().Content
		want := ansi.NewStyle(2).Styled(tc.marker + " write " + path)
		if !strings.Contains(view, "\n"+want+"\n") || strings.Count(view, path) != 1 {
			t.Fatalf("%s: expected one muted summary line %q in:\n%s", tc.status, want, view)
		}
		if strings.Contains(view, "file body") || strings.Contains(view, "[assistant]") {
			t.Fatalf("unexpected tool details or empty assistant header in:\n%s", view)
		}
	}

	c.showTools = true
	if view := m.chatView().Content; !strings.Contains(view, `"content": "file body"`) {
		t.Fatalf("/tools should still show full arguments:\n%s", view)
	}
}

func TestToolSummary(t *testing.T) {
	s := &screen{} // Styling disabled.
	for _, tc := range []struct {
		name, status, args, want string
		width                    int
	}{
		{"read", "pending", `{"path":"notes.txt"}`, "· read notes.txt", 30},
		{"edit", "waiting", `{"path":"notes.txt","edits":[]}`, "· edit notes.txt", 30},
		{"bash", "running", `{"timeout":10,"command":"echo Hello"}`, "· [10s] bash\n  echo Hello", 30},
		{"bash", "sleeping", `{"command":"echo hi\n\u001b[31mecho bye"}`, "· bash\n  echo hi echo bye", 30},
		{"bash", "succeeded", `{"timeout":0.5,"command":"echo Hello world"}`, "✓ [0.5s] bash\n  echo Hello…", 13},
		{"bash", "failed", `{"timeout":-1}`, "✗ bash", 30},
		{"write", "interrupted", `{"path":"long-file-name"}`, "✗ write lo…", 11},
		{"read", "unknown", `{"path":42}`, "? read", 30},
		{"write", "succeeded", `{}`, "✓ write", 30},
		{"custom", "failed", `{"path":"not shown"}`, "✗ custom", 30},
	} {
		call := toolCall{Name: tc.name, Status: tc.status}
		if err := json.Unmarshal([]byte(tc.args), &call.Arguments); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(s.toolSummaryLines(call, tc.width), "\n"); got != tc.want {
			t.Errorf("%s %s: got %q, want %q", tc.name, tc.status, got, tc.want)
		}
	}
}

func TestToolPanelSelectedRowAndOmittedArguments(t *testing.T) {
	c := &chatScreen{state: chatState{Messages: []chatMessage{{ToolCalls: []toolCall{
		{ID: "first", Name: "read", Status: "succeeded"},
		{ID: "second", Name: "write", Status: "failed", ArgumentsTruncated: true},
	}}}}}
	c.tools.selected = "second"
	lines := c.toolPanelLines(60)
	if got := lines[c.tools.selectedLine]; got != "> write · failed · second" {
		t.Fatalf("selected row = %q", got)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "[arguments omitted: snapshot size limit]") {
		t.Fatal("missing truncation marker")
	}
	c.moveToolSelection(false)
	lines = c.toolPanelLines(60)
	if got := lines[c.tools.selectedLine]; got != "> read · succeeded · first" {
		t.Fatalf("selected row after moving up = %q", got)
	}
}
