package huddles

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode"

	durable "github.com/dector/pwk/server/internal/pwkengine"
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

const setUsage = "Usage: /set model <model>; /set model-id <exact-id>; /set default; /set reason <off|minimal|low|medium|high|xhigh|max>; /set mod <model> <reason>"

const invalidSettingsModel = "model must be 1–512 bytes without control characters"

func isModelSelection(content string) bool {
	fields := strings.Fields(content)
	return len(fields) >= 2 && fields[0] == "/set" && slices.Contains([]string{"model", "model-id", "default", "mod"}, fields[1])
}

// The UI displays provider/model, but the provider expects just the model ID.
func normalizeModelID(model string) string {
	return strings.TrimPrefix(model, "pwk/")
}

func validSettingsModel(model string) bool {
	return strings.TrimSpace(model) != "" && len(model) <= 512 && strings.IndexFunc(model, unicode.IsControl) < 0
}

func validThinkingLevel(level string) bool {
	switch level {
	case "off", "minimal", "low", "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}

func settingsSummary(config durable.Config) string {
	return fmt.Sprintf("Model: %s\nReasoning: %s", config.Model, config.ThinkingLevel)
}

func parseSettings(content string, old durable.Config) (durable.Config, bool, error) {
	fields := strings.Fields(content)
	invalid := func() (durable.Config, bool, error) {
		return old, false, &durable.Error{Code: "configuration", Message: setUsage}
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
		next.Model = normalizeModelID(fields[2])
	case len(fields) == 3 && fields[1] == "model-id":
		next.Model = fields[2]
	case len(fields) == 3 && fields[1] == "reason":
		next.ThinkingLevel = fields[2]
	case len(fields) == 4 && fields[1] == "mod":
		next.Model, next.ThinkingLevel = normalizeModelID(fields[2]), fields[3]
	default:
		return invalid()
	}
	if !validSettingsModel(next.Model) {
		return old, false, &durable.Error{Code: "configuration", Message: invalidSettingsModel}
	}
	if (fields[1] == "reason" || fields[1] == "mod") && !validThinkingLevel(next.ThinkingLevel) {
		return invalid()
	}
	return next, false, nil
}

func (s *Store) Notices(ctx context.Context, uid string) ([]Notice, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, content, created_at FROM huddle_notices WHERE huddle_uid = ? AND content <> '' ORDER BY created_at, id`, uid)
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
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM huddle_notices WHERE huddle_uid = ? AND id = ?)`, uid, id).Scan(&exists)
	return exists, err
}

// saveConfigNotice commits the configuration and its idempotency record together.
// Empty content records a request without adding a visible system notice.
// The caller holds the huddle lock across engine configuration and this commit.
func (s *Store) saveConfigNotice(ctx context.Context, uid, requestID string, config durable.Config, notice string) error {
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
	result, err := tx.ExecContext(ctx, `UPDATE huddles SET config = ?, updated_at = ? WHERE uid = ? AND deleted_at IS NULL`, string(data), now, uid)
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
	if _, err := tx.ExecContext(ctx, `INSERT INTO huddle_notices (huddle_uid, id, content, created_at) VALUES (?, ?, ?, ?)`, uid, requestID, notice, now); err != nil {
		return err
	}
	return tx.Commit()
}

func toolToggleUsage() string {
	choices := make([]string, 0, 2*len(configurableTools))
	for _, tool := range configurableTools {
		choices = append(choices, "+"+tool, "-"+tool)
	}
	return "<" + strings.Join(choices, "|") + ">"
}

func toggleTool(content string, old durable.Config) (durable.Config, string, error) {
	fields := strings.Fields(content)
	if len(fields) == 2 {
		arg := fields[1]
		tool := arg[1:]
		if slices.Contains(configurableTools, tool) {
			next := old
			switch arg[0] {
			case '+':
				if !slices.Contains(old.Tools, tool) {
					next.Tools = append(slices.Clone(old.Tools), tool)
				}
				return next, "Tool enabled: " + tool, nil
			case '-':
				next.Tools = slices.DeleteFunc(slices.Clone(old.Tools), func(name string) bool { return name == tool })
				return next, "Tool disabled: " + tool, nil
			}
		}
	}
	return old, "", &durable.Error{Code: "configuration", Message: "Usage: /tool " + toolToggleUsage() + " (alias: /t)"}
}

func (h *Chat) setSettings(ctx context.Context, uid string, huddle Huddle, cmd chatCommand, send func(any)) {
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
	old := *huddle.Config
	var next durable.Config
	var ghost bool
	var notice string
	switch cmd.Type {
	case "toggle_preset":
		if huddle.Lifecycle != "created" {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "config_frozen", Message: "presets can only be switched before /start"})
			return
		}
		next, err = h.togglePreset(ctx, old)
	case "mode":
		if huddle.Lifecycle != "created" {
			send(engineError(cmd.RequestID, &durable.Error{Code: "config_frozen", Message: "mode can only be changed before /start"}))
			return
		}
		next, err = selectMode(cmd.Content, old)
		notice = "Mode: " + next.Mode
	case "toggle_tool":
		next, notice, err = toggleTool(cmd.Content, old)
	default:
		fields := strings.Fields(cmd.Content)
		if len(fields) == 2 && fields[0] == "/set" && fields[1] == "default" {
			var defaults durable.Config
			defaults, err = h.engine.Preview(ctx, old.CWD)
			next = old
			next.Model = defaults.Model
			if err == nil && !validSettingsModel(next.Model) {
				err = &durable.Error{Code: "configuration", Message: invalidSettingsModel}
			}
		} else {
			next, ghost, err = parseSettings(cmd.Content, old)
		}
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
	var appliedLive bool
	if cmd.Type != "mode" && (cmd.Type != "toggle_tool" || huddle.Lifecycle == "started") {
		defer h.prepareActivity(uid)()
		if huddle.Lifecycle == "started" {
			err = h.engine.Configure(ctx, uid, old, next)
			appliedLive = err == nil
			var engineErr *durable.Error
			if next.Model != old.Model && errors.As(err, &engineErr) && engineErr.Code == "saved_model_unavailable" {
				// Validate without activation. The saved config must be committed before
				// a refresh can resume the conversation with the replacement model.
				err = h.engine.Prepare(ctx, uid, next)
			}
		} else {
			err = h.engine.Prepare(ctx, uid, next)
		}
	}
	if err != nil {
		send(engineError(cmd.RequestID, err))
		return
	}
	if err := h.store.saveConfigNotice(ctx, uid, cmd.RequestID, next, notice); err != nil {
		if appliedLive {
			// The request may already be cancelled. Roll back with a fresh deadline.
			rollbackCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			rollbackErr := h.engine.Configure(rollbackCtx, uid, next, old)
			cancel()
			if rollbackErr != nil {
				slog.Error("huddle configuration rollback failed", "uid", uid, "save_error", err, "rollback_error", rollbackErr)
				err = &durable.Error{Code: "configuration", Message: "settings could not be saved or restored; restart the server before retrying"}
			}
		}
		if !errors.Is(err, context.Canceled) {
			slog.Error("save huddle settings failed", "uid", uid, "error", err)
		}
		send(engineError(cmd.RequestID, err))
		return
	}
	send(ackFrame{Type: "ack", RequestID: cmd.RequestID})
	h.notifyChanged(uid)
}
