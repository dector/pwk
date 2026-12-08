package sessions

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"pwk/server/internal/engine"
)

// Notice is a durable system message, independent of engine conversation history.
type Notice struct {
	ID        string `json:"id"`
	Content   string `json:"content"`
	CreatedAt string `json:"created_at,omitempty"`
}

type noticeFrame struct {
	Type       string `json:"type"`
	RequestID  string `json:"requestId"`
	Content    string `json:"content"`
	Persistent bool   `json:"persistent"`
}

const setUsage = "Usage: /set model <model>; /set reason <off|minimal|low|medium|high|xhigh|max>; /set mod <model> <reason>"

func settingsSummary(config engine.Config) string {
	return fmt.Sprintf("Model: %s\nReasoning: %s", config.Model, config.ThinkingLevel)
}

func parseSettings(content string, old engine.Config) (engine.Config, bool, error) {
	fields := strings.Fields(content)
	invalid := func() (engine.Config, bool, error) {
		return old, false, &engine.Error{Code: "configuration", Message: setUsage}
	}
	if len(fields) == 0 || fields[0] != "/set" {
		return invalid()
	}
	if len(fields) == 1 {
		return old, true, nil
	}
	next := old
	switch {
	case len(fields) == 3 && fields[1] == "model":
		next.Model = fields[2]
	case len(fields) == 3 && fields[1] == "reason":
		next.ThinkingLevel = fields[2]
	case len(fields) == 4 && fields[1] == "mod":
		next.Model, next.ThinkingLevel = fields[2], fields[3]
	default:
		return invalid()
	}
	if len(next.Model) == 0 || len(next.Model) > 512 || strings.IndexFunc(next.Model, unicode.IsControl) >= 0 {
		return old, false, &engine.Error{Code: "configuration", Message: "model must be 1–512 bytes without control characters"}
	}
	if fields[1] != "model" {
		switch next.ThinkingLevel {
		case "off", "minimal", "low", "medium", "high", "xhigh", "max":
		default:
			return invalid()
		}
	}
	return next, false, nil
}

func (s *Store) Notices(ctx context.Context, uid string) ([]Notice, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, content, created_at FROM session_notices WHERE session_uid = ? AND content <> '' ORDER BY created_at, id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	notices := make([]Notice, 0)
	for rows.Next() {
		var notice Notice
		if err := rows.Scan(&notice.ID, &notice.Content, &notice.CreatedAt); err != nil {
			return nil, err
		}
		notices = append(notices, notice)
	}
	return notices, rows.Err()
}

func (s *Store) hasNotice(ctx context.Context, uid, id string) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM session_notices WHERE session_uid = ? AND id = ?)`, uid, id).Scan(&exists)
	return exists, err
}

// saveConfigNotice commits the configuration and its idempotency record together.
// Empty content records a request without adding a visible system notice.
// The caller holds the session lock across engine configuration and this commit.
func (s *Store) saveConfigNotice(ctx context.Context, uid, requestID string, config engine.Config, notice string) error {
	data, err := json.Marshal(config)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(timestampLayout)
	result, err := tx.ExecContext(ctx, `UPDATE sessions SET config = ?, updated_at = ? WHERE uid = ? AND deleted_at IS NULL`, string(data), now, uid)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO session_notices (session_uid, id, content, created_at) VALUES (?, ?, ?, ?)`, uid, requestID, notice, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (h *Chat) setSettings(ctx context.Context, uid string, session Session, cmd chatCommand, send func(any)) {
	exists, err := h.store.hasNotice(ctx, uid, cmd.RequestID)
	if err != nil {
		send(engineError(cmd.RequestID, err))
		return
	}
	if exists {
		send(ackFrame{Type: "ack", RequestID: cmd.RequestID})
		h.notifyChanged(uid)
		return
	}
	old := *session.Config
	var next engine.Config
	var ghost bool
	var notice string
	switch cmd.Type {
	case "toggle_preset":
		if session.Lifecycle != "created" {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "config_frozen", Message: "presets can only be switched before /start"})
			return
		}
		next, err = h.togglePreset(ctx, old)
	case "mode":
		if session.Lifecycle != "created" {
			send(engineError(cmd.RequestID, &engine.Error{Code: "config_frozen", Message: "mode can only be changed before /start"}))
			return
		}
		next, err = selectMode(cmd.Content, old)
		notice = "Mode: " + next.Mode
	default:
		next, ghost, err = parseSettings(cmd.Content, old)
		notice = "Settings updated\n" + settingsSummary(next)
	}
	if err != nil {
		send(engineError(cmd.RequestID, err))
		return
	}
	if ghost {
		send(noticeFrame{Type: "notice", RequestID: cmd.RequestID, Content: settingsSummary(old) + "\n" + setUsage, Persistent: false})
		return
	}
	if cmd.Type != "mode" {
		defer h.prepareActivity(uid)()
		if session.Lifecycle == "started" {
			err = h.engine.Configure(ctx, uid, old, next)
		} else {
			err = h.engine.Prepare(ctx, uid, next)
		}
	}
	if err != nil {
		send(engineError(cmd.RequestID, err))
		return
	}
	if err := h.store.saveConfigNotice(ctx, uid, cmd.RequestID, next, notice); err != nil {
		if session.Lifecycle == "started" {
			// The request may already be cancelled. Roll back with a fresh deadline.
			rollbackCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			rollbackErr := h.engine.Configure(rollbackCtx, uid, next, old)
			cancel()
			if rollbackErr != nil {
				slog.Error("session configuration rollback failed", "uid", uid, "save_error", err, "rollback_error", rollbackErr)
				err = &engine.Error{Code: "configuration", Message: "settings could not be saved or restored; restart the server before retrying"}
			}
		}
		if !errors.Is(err, context.Canceled) {
			slog.Error("save session settings failed", "uid", uid, "error", err)
		}
		send(engineError(cmd.RequestID, err))
		return
	}
	send(ackFrame{Type: "ack", RequestID: cmd.RequestID})
	h.notifyChanged(uid)
}
