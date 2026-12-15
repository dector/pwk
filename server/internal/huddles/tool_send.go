package huddles

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	durable "github.com/dector/pwk/server/internal/pwkengine"
	"github.com/dector/pwk/server/internal/pwkpolicy"
)

const toolSendPrefix = "pwk:send-tools:"

func applyToolChanges(enabled, changes []string) ([]string, error) {
	next := append([]string{}, enabled...)
	seen := make(map[string]bool)
	for _, change := range changes {
		if len(change) < 2 || (change[0] != '+' && change[0] != '-') ||
			!slices.Contains(configurableTools, change[1:]) || seen[change[1:]] {
			return nil, &durable.Error{Code: "invalid_command", Message: "Invalid or repeated tool change"}
		}
		name := change[1:]
		seen[name] = true
		if change[0] == '-' {
			next = slices.DeleteFunc(next, func(tool string) bool { return tool == name })
		} else if !slices.Contains(next, name) {
			next = append(next, name)
		}
	}
	return next, nil
}

type pendingToolSend struct {
	requestID string
	encoded   string
	tools     []string
}

// The journal identifies the config to publish if, and only if, the worker
// committed the matching prompt and tool changes in its own transaction.
func (s *Store) lookupToolSend(ctx context.Context, uid, workspaceKey string) (pendingToolSend, bool, error) {
	var pending pendingToolSend
	err := s.db.QueryRowContext(ctx, `SELECT request_id, tools FROM huddle_tool_sends WHERE huddle_uid = ?`, uid).
		Scan(&pending.requestID, &pending.encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return pending, false, nil
	}
	if err != nil {
		return pending, false, err
	}
	if err := json.Unmarshal([]byte(pending.encoded), &pending.tools); err != nil {
		return pending, false, err
	}
	if s.toolSubmitReceipt == nil {
		return pending, false, &durable.Error{Code: "configuration", Message: "Cannot recover a staged tool send with this engine"}
	}
	id, err := s.toolSubmitReceipt(ctx, uid, workspaceKey, pending.requestID)
	return pending, id != "", err
}

func (s *Store) settleToolSend(ctx context.Context, uid string, pending pendingToolSend, committed bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	removed, err := tx.ExecContext(ctx, `DELETE FROM huddle_tool_sends WHERE huddle_uid = ? AND request_id = ?`, uid, pending.requestID)
	if err != nil {
		return err
	}
	count, err := removed.RowsAffected()
	if err != nil {
		return err
	}
	if committed && count != 0 {
		_, err = tx.ExecContext(ctx, `UPDATE huddles SET config = json_set(config, '$.tools', json(?)), updated_at = ? WHERE uid = ?`,
			pending.encoded, time.Now().UTC().Format(timestampLayout), uid)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// The caller holds the huddle operation lock. A read of the worker's receipt
// runs in its command lane, after any in-flight attempt for this huddle.
func (s *Store) resolveToolSend(ctx context.Context, uid string, config *durable.Config) error {
	pending, committed, err := s.lookupToolSend(ctx, uid, config.WorkspaceKey())
	if err != nil || pending.requestID == "" {
		return err
	}
	if err := s.settleToolSend(ctx, uid, pending, committed); err != nil {
		return err
	}
	if committed {
		config.Tools = pending.tools
	}
	return nil
}

func (h *Chat) submitToolChanges(ctx context.Context, huddle Huddle, cmd chatCommand, tools []string) (pwkpolicy.SubmissionReceipt, error) {
	policy := policyOperations(h.engine)
	requestID := toolSendPrefix + cmd.RequestID
	old := *huddle.Config
	id, err := policy.ToolSubmitReceipt(ctx, huddle.UID, old.WorkspaceKey(), requestID)
	if err != nil || id != "" {
		// A retry after admission must not reapply its changes over a newer config.
		return pwkpolicy.SubmissionReceipt{ID: id}, err
	}
	encoded, err := json.Marshal(tools)
	if err != nil {
		return pwkpolicy.SubmissionReceipt{}, err
	}
	pending := pendingToolSend{requestID: requestID, encoded: string(encoded)}
	if _, err := h.store.db.ExecContext(ctx, `INSERT INTO huddle_tool_sends (huddle_uid, request_id, tools) VALUES (?, ?, ?)`,
		huddle.UID, requestID, pending.encoded); err != nil {
		return pwkpolicy.SubmissionReceipt{}, err
	}
	defer h.notifyChanged(huddle.UID)
	receipt, err := policy.SubmitWithTools(ctx, huddle.UID, old, requestID, cmd.Content, tools, toneTransition(cmd.Tone))
	if err != nil {
		// Leave the journal for recovery: a timeout is not proof of rejection.
		return pwkpolicy.SubmissionReceipt{}, err
	}
	if receipt.ID == "" {
		return pwkpolicy.SubmissionReceipt{}, &durable.Error{Code: "engine_error", Message: "Missing tool send receipt"}
	}
	saveCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	return receipt, h.store.settleToolSend(saveCtx, huddle.UID, pending, true)
}
