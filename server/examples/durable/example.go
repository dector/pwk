package example

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/dector/pwk/server/pkg/go-durable"
)

type Result struct {
	ConversationID  durable.ConversationID
	Receipt         durable.Submission
	FinishedReplyID uint64
	History         durable.EntryPage
}

// Run submits one prompt, waits for its reply, and reads the newest committed
// entries after reopening the runtime. Use an idle key with no concurrent
// writers and a fresh requestID. Pass a deadline in ctx to bound the wait.
func Run(ctx context.Context, dataDir string, provider durable.ProviderConfig, key, cwd, content, requestID string) (Result, error) {
	var result Result
	absCwd, err := filepath.Abs(cwd)
	if err != nil {
		return result, fmt.Errorf("resolve working directory: %w", err)
	}
	opts := durable.Options{DataDir: dataDir, Provider: provider}
	rt, err := durable.Open(ctx, opts)
	if err != nil {
		return result, fmt.Errorf("open runtime: %w", err)
	}
	defer rt.Close()

	c, err := rt.OpenConversation(ctx, key, durable.ConversationConfig{WorkingDirectory: absCwd})
	if err != nil {
		return result, fmt.Errorf("open conversation: %w", err)
	}
	result.ConversationID = c.ID()
	// Subscribe before admission so even a fast reply can be observed.
	sub, err := c.Subscribe(ctx)
	if err != nil {
		return result, fmt.Errorf("subscribe: %w", err)
	}
	defer sub.Cancel()
	initial := sub.Snapshot.State
	if initial.Status != "idle" {
		return result, fmt.Errorf("expected an idle conversation, got %s: %s", initial.Status, initial.Error)
	}
	result.Receipt, err = c.Submit(ctx, durable.InputDraft{Content: content, RequestID: requestID, WhenBusy: durable.RejectWhenBusy})
	if err != nil {
		return result, fmt.Errorf("submit prompt: %w", err)
	}
	for result.FinishedReplyID == 0 {
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case <-sub.Done:
			if err := ctx.Err(); err != nil {
				return result, err
			}
			return result, errors.New("subscription ended before the reply finished")
		case update, ok := <-sub.Updates:
			if !ok {
				return result, errors.New("state updates ended before the reply finished")
			}
			state := update.State
			if state.Status == "failed" {
				return result, fmt.Errorf("reply failed: %s", state.Error)
			}
			// Updates can coalesce, so no running state is required.
			if state.Status == "idle" && state.FinishedReplyID > initial.FinishedReplyID {
				result.FinishedReplyID = state.FinishedReplyID
			}
		}
	}

	if err := rt.Close(); err != nil {
		return result, fmt.Errorf("close before reopening: %w", err)
	}
	reopened, err := durable.Open(ctx, opts)
	if err != nil {
		return result, fmt.Errorf("reopen runtime: %w", err)
	}
	defer reopened.Close()
	result.History, err = reopened.CommittedHistory(key).Entries(ctx, durable.EntryQuery{}, 20, durable.EntryCursor{})
	if err != nil {
		return result, fmt.Errorf("read committed entries: %w", err)
	}
	return result, nil
}
