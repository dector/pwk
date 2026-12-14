package huddles

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

const handoffPrompt = `Create a handoff for me so I can continue in a fresh huddle instead of compacting this one.
Use the handoff tool with a short, descriptive title and a self-contained summary. Include the goal, key decisions and constraints, what was done, where you stopped, what remains, relevant files, check results, and blockers. Do not include secrets or do any more task work here.
On success, tell me the new huddle's title and ID so I can switch to it. If the tool cannot create the handoff, give me the summary here and explain what failed. If it reports a huddle ID, include it.`

// CreateHandoff is called by the embedded engine after it checks the run-scoped grant.
func (h *Chat) CreateHandoff(ctx context.Context, sourceUID, title, summary string) durable.DelegationResult {
	failure := func(message string) durable.DelegationResult {
		return durable.DelegationResult{Output: message, IsError: true, Retryable: true}
	}
	title, summary = strings.TrimSpace(title), strings.TrimSpace(summary)
	if title == "" || len(title) > 256 || strings.ContainsAny(title, "\x00\r\n") ||
		summary == "" || len(summary) > 60<<10 || strings.ContainsRune(summary, 0) {
		return failure("Provide a nonempty single-line title (up to 256 bytes) and summary (up to 60 KiB), without NUL bytes.")
	}
	setup, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	source, err := h.store.Get(setup, sourceUID)
	if err != nil || source.Config == nil || source.Lifecycle != "started" {
		return failure("The source huddle is not available for a handoff.")
	}

	// After starting creation, finish seeding the destination even if the
	// source turn is interrupted, so it isn't left with an empty huddle.
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return failure("The handoff was canceled before creation.")
	}
	config := *source.Config
	if config.WorkspaceKey() == "" {
		uuid, err := discoverProjectUUID(source.CWD)
		if err != nil {
			return failure("Could not resolve the source huddle's project.")
		}
		config.ProjectUUID = uuid
		if uuid == "" {
			config.DirectoryKey = directoryKey(source.CWD)
		}
	}
	destination, err := h.store.createHandoff(finish, sourceUID, title, source.CWD, config)
	if err != nil {
		var handoffErr *durable.Error
		if errors.As(err, &handoffErr) && handoffErr.Code == handoffNotChainTail {
			return durable.DelegationResult{Output: handoffErr.Message, IsError: true}
		}
		slog.Error("create handoff huddle", "source", sourceUID, "error", err)
		return durable.DelegationResult{Output: "Could not confirm creation of the handoff huddle. Check the huddle list before retrying.", IsError: true}
	}
	h.notifyChanged(sourceUID)
	if err := h.seedHandoff(finish, destination.UID, config, summary); err != nil {
		slog.Error("seed handoff huddle", "uid", destination.UID, "error", err)
		return durable.DelegationResult{ChildUID: destination.UID, IsError: true,
			Output: fmt.Sprintf("Created %q (huddle ID: %s), but could not confirm submission of the summary.", title, destination.UID)}
	}
	return durable.DelegationResult{ChildUID: destination.UID,
		Output: fmt.Sprintf("Created %q (huddle ID: %s) and submitted the handoff summary.", title, destination.UID)}
}

func (h *Chat) seedHandoff(ctx context.Context, uid string, config durable.Config, summary string) error {
	unlock, err := h.store.lockHuddle(ctx, uid)
	if err != nil {
		return err
	}
	defer unlock()
	defer h.prepareActivity(uid)()
	sub, err := h.startHuddle(ctx, uid, config)
	if err != nil {
		return err
	}
	defer sub.Cancel()
	_, err = h.submitInput(ctx, uid, config, durable.InputDraft{
		RequestID: "pwk:handoff:first", WhenBusy: durable.RejectWhenBusy,
		Content: "This is a handoff from a previous huddle. Acknowledge it and wait for me before continuing the task.\n\n" + summary,
	})
	return err
}

func (h *Chat) submitHandoff(ctx context.Context, uid string, config durable.Config, requestID string) (durable.SubmissionID, error) {
	if _, err := handoffChain(ctx, h.store.db, uid); err != nil {
		return "", err
	}
	conversation, err := h.engine.OpenConversation(ctx, uid, config)
	if err != nil {
		return "", err
	}
	submission, err := durable.SubmitHandoff(ctx, conversation, durable.InputDraft{
		RequestID: requestID, Content: handoffPrompt, WhenBusy: durable.RejectWhenBusy,
	})
	return submission.ID(), err
}
