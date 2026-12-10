package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

type forkSelection struct {
	EntryID   string `json:"entryId"`
	Role      string `json:"role"`
	RequestID string `json:"requestId"`
}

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

func (m model) startFork() tea.Cmd {
	c := m.chat
	if c.timelineFork == nil || c.forking != nil {
		return nil
	}
	selection := *c.timelineFork
	selection.RequestID = c.forkRetries[selection.EntryID]
	if selection.RequestID == "" {
		selection.RequestID = newRequestID()
	}
	op := &forkRequest{forkSelection: selection, source: c, generation: c.generation}
	c.forking, c.notice = op, "Forking…"
	endpoint := m.serverURL + "/huddles/" + url.PathEscape(c.huddle.UID) + "/fork"
	project := c.huddle.Config.ProjectUUID
	return func() tea.Msg {
		result := forkResult{request: op}
		// The operation can finish after the source view closes. The result
		// handler, not cancellation of the HTTP request, controls navigation.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		body, _ := json.Marshal(selection)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			result.err = err
			return result
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := m.client.Do(req)
		if err != nil {
			result.err, result.uncertain = err, true
			return result
		}
		defer res.Body.Close()
		decoder := json.NewDecoder(io.LimitReader(res.Body, 2<<20))
		if res.StatusCode != http.StatusCreated && res.StatusCode != http.StatusOK {
			var detail struct {
				Error string `json:"error"`
			}
			_ = decoder.Decode(&detail)
			if detail.Error == "" {
				detail.Error = res.Status
			}
			result.err = fmt.Errorf("%s", detail.Error)
			result.uncertain = res.StatusCode >= 500 || res.StatusCode == http.StatusRequestTimeout
			return result
		}
		if err := decoder.Decode(&result.huddle); err != nil || !strings.HasPrefix(result.huddle.UID, "fork-") ||
			result.huddle.Config == nil || result.huddle.Config.ProjectUUID != project {
			result.err, result.uncertain = fmt.Errorf("invalid fork response"), true
		}
		return result
	}
}

func (m model) finishFork(result forkResult) (tea.Model, tea.Cmd) {
	op := result.request
	c := op.source
	if c.forking != op {
		return m, nil
	}
	c.forking, c.timelineFork = nil, nil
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
