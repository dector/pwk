package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/pwk/api"
)

func TestRenameSuggestionRequiresSave(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
		switch r.Method + " " + r.URL.Path {
		case "POST /huddles/one/title-suggestion":
			fmt.Fprint(w, `{"title":"New title"}`)
		case "PATCH /huddles/one":
			var input struct{ Title string }
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Title != "New title!" {
				t.Errorf("unexpected rename: %+v, %v", input, err)
			}
			fmt.Fprint(w, `{"uid":"one","title":"New title!"}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	original := huddle{wireHuddle: wireHuddle{UID: "one", Title: "Original", Lifecycle: "started"}}
	m := model{client: testAPIClient(t, srv.URL), huddles: []huddle{original}}
	m.openRenameDialog(original)
	press := func(key tea.KeyPressMsg) tea.Cmd {
		next, cmd := m.Update(key)
		m = next.(model)
		return cmd
	}
	ctrlS := tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	suggest := press(ctrlS)
	if suggest == nil || press(ctrlS) != nil || press(enter) != nil {
		t.Fatal("expected one suggestion at a time, with no save while waiting")
	}
	next, cmd := m.Update(suggest())
	m = next.(model)
	if cmd != nil || m.rename.title != "New title" || m.huddles[0].Title != "Original" {
		t.Fatalf("suggestion should only fill the field: %+v", m.rename)
	}
	press(tea.KeyPressMsg{Code: '!', Text: "!"})
	save := press(enter)
	if save == nil {
		t.Fatal("expected a rename request")
	}
	next, _ = m.Update(save())
	m = next.(model)
	if m.rename != nil || m.huddles[0].Title != "New title!" {
		t.Fatal("expected the edited suggestion to be saved")
	}
}

func TestRenameIgnoresSuggestionForClosedDialog(t *testing.T) {
	h := huddle{wireHuddle: wireHuddle{UID: "one", Title: "Original", Lifecycle: "started"}}
	m := model{}
	m.openRenameDialog(h)
	old := m.rename
	m.suggestRenameTitle()
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = next.(model)
	if m.rename != nil {
		t.Fatal("expected Esc to close the dialog")
	}
	m.openRenameDialog(h)
	m.applyRenameSuggestion(renameSuggestionLoaded{dialog: old, title: "Stale suggestion"})
	if m.rename.title != "Original" {
		t.Fatal("stale suggestion changed the new dialog")
	}
}
