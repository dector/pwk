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

type sendConfigPatch struct {
	Tools          []string                `json:"tools"`
	Skills         *[]string               `json:"skills,omitempty"`
	SystemPrompt   *string                 `json:"system_prompt,omitempty"`
	SkillSelection *durable.SkillSelection `json:"skill_selection,omitempty"`
}

func (patch sendConfigPatch) apply(config *durable.Config) {
	config.Tools = patch.Tools
	if patch.Skills != nil {
		config.Skills = *patch.Skills
		config.SkillSelection = patch.SkillSelection
	}
	if patch.SystemPrompt != nil {
		config.SystemPrompt = *patch.SystemPrompt
	}
}

type pendingToolSend struct {
	requestID string
	patch     sendConfigPatch
}

// The journal identifies the config to publish if, and only if, the worker
// committed the matching prompt and tool changes in its own transaction.
func (s *Store) lookupToolSend(ctx context.Context, uid, workspaceKey string) (pendingToolSend, bool, error) {
	var pending pendingToolSend
	var encoded string
	err := s.db.QueryRowContext(ctx, `SELECT request_id, tools FROM huddle_tool_sends WHERE huddle_uid = ?`, uid).
		Scan(&pending.requestID, &encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return pending, false, nil
	}
	if err != nil {
		return pending, false, err
	}
	// Before skills were configurable, the journal stored just a tool array.
	if len(encoded) != 0 && encoded[0] == '[' {
		err = json.Unmarshal([]byte(encoded), &pending.patch.Tools)
	} else {
		err = json.Unmarshal([]byte(encoded), &pending.patch)
	}
	if err != nil {
		return pending, false, err
	}
	if pending.patch.Tools == nil || pending.patch.Skills != nil && pending.patch.SystemPrompt == nil {
		return pending, false, errors.New("invalid pending tool or skill configuration")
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
		encoded, err := json.Marshal(pending.patch)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE huddles SET config = json_patch(config, ?), updated_at = ? WHERE uid = ?`,
			string(encoded), time.Now().UTC().Format(timestampLayout), uid)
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
		pending.patch.apply(config)
	}
	return nil
}

func (h *Chat) submitToolChanges(ctx context.Context, huddle Huddle, cmd chatCommand, tools []string, planned *durable.Config) (pwkpolicy.SubmissionReceipt, error) {
	policy := policyOperations(h.engine)
	requestID := toolSendPrefix + cmd.RequestID
	old := *huddle.Config
	id, err := policy.ToolSubmitReceipt(ctx, huddle.UID, old.WorkspaceKey(), requestID)
	if err != nil || id != "" {
		// A retry after admission must not reapply its changes over a newer config.
		return pwkpolicy.SubmissionReceipt{ID: id}, err
	}
	next := old
	next.Tools = tools
	patch := sendConfigPatch{Tools: tools}
	if len(cmd.SkillChanges) > 0 {
		if planned != nil {
			next = *planned
		} else if err := applySkillChanges(&next, cmd.SkillChanges); err != nil {
			return pwkpolicy.SubmissionReceipt{}, err
		}
		patch.Skills, patch.SystemPrompt, patch.SkillSelection = &next.Skills, &next.SystemPrompt, next.SkillSelection
	}
	if cmd.Spanish != nil {
		next.SystemPrompt = withSpanish(next.SystemPrompt, *cmd.Spanish)
		patch.SystemPrompt = &next.SystemPrompt
	}
	encoded, err := json.Marshal(patch)
	if err != nil {
		return pwkpolicy.SubmissionReceipt{}, err
	}
	pending := pendingToolSend{requestID: requestID, patch: patch}
	if _, err := h.store.db.ExecContext(ctx, `INSERT INTO huddle_tool_sends (huddle_uid, request_id, tools) VALUES (?, ?, ?)`,
		huddle.UID, requestID, string(encoded)); err != nil {
		return pwkpolicy.SubmissionReceipt{}, err
	}
	defer h.notifyChanged(huddle.UID)
	receipt, err := policy.SubmitWithTools(ctx, huddle.UID, old, requestID, cmd.Content, next, toneTransition(cmd.Tone))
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
