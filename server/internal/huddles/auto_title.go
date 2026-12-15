package huddles

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"time"
)

// The caller holds the huddle lock after accepting a prompt. Persist the claim
// before releasing admission so later prompts cannot replace the first one.
func (h *Chat) maybeAutoTitle(huddle Huddle, prompt string) {
	if !huddle.autoTitlePending {
		return
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" || strings.HasPrefix(prompt, "/") || strings.HasPrefix(prompt, "!") {
		return
	}
	suggester, ok := h.engine.(titleSuggester)
	if !ok || h.titleCtx == nil {
		return
	}
	uid := huddle.UID
	ctx, cancel := context.WithTimeout(h.titleCtx, 10*time.Second)
	var claimed string
	err := h.store.db.QueryRowContext(ctx, `
		UPDATE huddles SET auto_title_state = 'attempted'
		WHERE uid = ? AND deleted_at IS NULL AND auto_title_state = 'pending'
		RETURNING uid`, uid).Scan(&claimed)
	if err != nil {
		cancel()
		if !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, context.Canceled) {
			slog.Warn("claim automatic huddle title", "uid", uid, "error", err)
		}
		return
	}
	go func() {
		defer cancel()
		first := historyExcerpt("user", prompt)
		if first == nil {
			return
		}
		title, err := suggester.SuggestTitle(ctx, first.Text)
		if err != nil || strings.TrimSpace(title) == "" {
			return
		}
		// Manual rename clears the claim, even when it saves the same text.
		result, err := h.store.db.ExecContext(ctx, `
			UPDATE huddles SET title = ?, updated_at = ?, auto_title_state = ''
			WHERE uid = ? AND deleted_at IS NULL AND auto_title_state = 'attempted'`,
			title, time.Now().UTC().Format(timestampLayout), uid)
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				slog.Warn("save automatic huddle title", "uid", uid, "error", err)
			}
			return
		}
		if count, _ := result.RowsAffected(); count != 0 {
			h.notifyChanged(uid)
		}
	}()
}
