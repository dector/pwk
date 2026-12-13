package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/pwk/api"
)

type forkSelection = pwkapi.ForkRequest

type forkRequest struct {
	forkSelection
	source     *chatScreen
	generation uint64
}

type forkResult struct {
	request   *forkRequest
	huddle    huddle
	err       error
	uncertain bool
}

type forkParentLoaded struct {
	generation uint64
	entryID    string
	parent     huddle
	err        error
}

func openForkParent(m *model) tea.Cmd {
	c := m.chat
	uid := c.huddle.ForkSourceUID
	if uid == "" {
		return nil
	}
	c.palette = nil
	client, generation, entryID := m.client, c.generation, c.huddle.ForkEntryID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		parent, err := client.GetHuddle(ctx, uid)
		return forkParentLoaded{generation, entryID, huddle{wireHuddle: parent}, err}
	}
}

func (m model) finishForkParent(msg forkParentLoaded) (tea.Model, tea.Cmd) {
	c := m.chat
	if c == nil || c.generation != msg.generation || m.gitloom != nil || m.rename != nil || m.blackout.active || c.draftReview != nil {
		return m, nil
	}
	if msg.err != nil {
		c.notice = "Could not open parent: " + msg.err.Error()
		return m, nil
	}
	return m.switchHuddleAt(msg.parent, msg.entryID)
}

func (c *chatScreen) canForkTimelineMessage() bool {
	return c.timelineAction != nil && c.timelineAction.ForkEntryID != "" &&
		c.huddle.Config.WorkspaceKey() != ""
}

func (m model) startFork() tea.Cmd {
	c := m.chat
	if !c.canForkTimelineMessage() || c.forking != nil {
		return nil
	}
	selection := forkSelection{EntryID: c.timelineAction.ForkEntryID, Role: c.timelineAction.Role}
	selection.RequestID = c.forkRetries[selection.EntryID]
	if selection.RequestID == "" {
		selection.RequestID = newRequestID()
	}
	op := &forkRequest{forkSelection: selection, source: c, generation: c.generation}
	c.forking, c.notice = op, "Forking…"
	uid := c.huddle.UID
	workspaceKey := c.huddle.Config.WorkspaceKey()
	return func() tea.Msg {
		result := forkResult{request: op}
		// The operation can finish after the source view closes. The result
		// handler, not cancellation of the HTTP request, controls navigation.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		forked, err := m.client.ForkHuddle(ctx, uid, selection)
		if err != nil {
			var status *pwkapi.HTTPError
			result.err = err
			result.uncertain = !errors.As(err, &status) || status.StatusCode >= 500 || status.StatusCode == http.StatusRequestTimeout
			return result
		}
		if !strings.HasPrefix(forked.UID, "fork-") || forked.Config.WorkspaceKey() != workspaceKey {
			result.err, result.uncertain = fmt.Errorf("invalid fork response"), true
			return result
		}
		result.huddle.wireHuddle = forked
		return result
	}
}

func (m model) finishFork(result forkResult) (tea.Model, tea.Cmd) {
	op := result.request
	c := op.source
	if c.forking != op {
		return m, nil
	}
	c.forking, c.timelineAction = nil, nil
	if c.notice == "Forking…" {
		c.notice = ""
	}
	if result.uncertain {
		if c.forkRetries == nil {
			c.forkRetries = make(map[string]string)
		}
		c.forkRetries[op.EntryID] = op.RequestID
		m.historyDirty = true
	} else {
		delete(c.forkRetries, op.EntryID)
	}
	if result.err != nil {
		c.notice = "Fork failed: " + result.err.Error()
		if result.uncertain {
			c.notice = "Fork unconfirmed; retry the same message · " + result.err.Error()
		}
		return m, nil
	}
	m.historyDirty = true
	if m.chat != c || c.generation != op.generation || m.gitloom != nil || m.rename != nil {
		if m.chat == nil && m.form == nil && m.rename == nil && m.menuUID == "" && !m.loading && !m.draftRecovery {
			return m.refreshHistory()
		}
		return m, nil
	}
	c.timeline = false
	c.disconnect()
	// openHuddle loads the current destination draft through normal sync.
	return m.openHuddle(result.huddle)
}
