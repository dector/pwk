package durable

import (
	"context"
	"slices"

	"github.com/dector/pwk/server/internal/pwkpolicy"
)

// BindPolicy supplies typed wire operations to the PWK adapter.
func BindPolicy(w *Worker) pwkpolicy.Operations[Config] {
	return pwkpolicy.Operations[Config]{
		SubmitWithTone:    w.submitWithTone,
		SubmitWithTools:   w.submitWithTools,
		ToolSubmitReceipt: w.toolSubmitReceipt,
		Queue: pwkpolicy.QueueOperations{
			PromptQueue:     w.enqueuePrompt,
			QueuePreviews:   w.queuePreviews,
			QueueItem:       w.queueItem,
			ChangeQueueItem: w.changeQueueItem,
			RecallQueueItem: w.recallQueueItem,
		},
		QueueStatus: pwkpolicy.QueueStatusOperations{
			QueueCounts:        w.queueCounts,
			ObserveQueueCounts: w.observeQueueCounts,
		},
	}
}

func (w *Worker) submitWithTone(ctx context.Context, id string, config Config, requestID, content string, tone pwkpolicy.ToneTransition) (pwkpolicy.SubmissionReceipt, error) {
	p, _, err := w.activate(ctx, id, config)
	if err != nil {
		return pwkpolicy.SubmissionReceipt{}, err
	}
	r, err := w.call(ctx, p, command{Method: "submit", HuddleID: id, Config: &config, RequestID: requestID, Content: content, ToneTransition: &tone})
	return pwkpolicy.SubmissionReceipt{ID: r.SubmissionID, Tone: r.Tone}, err
}

func (w *Worker) submitWithTools(ctx context.Context, id string, config Config, requestID, content string, next Config, tone *pwkpolicy.ToneTransition) (pwkpolicy.SubmissionReceipt, error) {
	p, _, err := w.activate(ctx, id, config)
	if err != nil {
		return pwkpolicy.SubmissionReceipt{}, err
	}
	tools := append([]string{}, next.Tools...)
	var skills *skillPrompt
	if config.SystemPrompt != next.SystemPrompt || !slices.Equal(config.Skills, next.Skills) {
		skills = &skillPrompt{Skills: append([]string{}, next.Skills...), SystemPrompt: next.SystemPrompt}
	}
	r, err := w.call(ctx, p, command{
		Method: "submit", HuddleID: id, Config: &config, RequestID: requestID, Content: content,
		NextTools: &tools, NextSkills: skills, ToneTransition: tone,
	})
	if err != nil {
		if ctx.Err() != nil {
			// The admission may have committed; recover from the durable receipt.
			w.fail(p, err)
		}
		return pwkpolicy.SubmissionReceipt{}, err
	}
	w.mu.Lock()
	if w.process == p && p.active[id] != nil {
		next.Tools = tools
		next.Skills = slices.Clone(next.Skills)
		p.active[id].config = next
	}
	w.mu.Unlock()
	return pwkpolicy.SubmissionReceipt{ID: r.SubmissionID, Tone: r.Tone}, nil
}

func (w *Worker) toolSubmitReceipt(ctx context.Context, id, workspaceKey, requestID string) (string, error) {
	r, err := w.readHistoryProjection(ctx, command{
		Method: "tool_submit_receipt", HuddleID: id, WorkspaceKey: workspaceKey, RequestID: requestID,
	})
	return r.SubmissionID, err
}

// PWKState returns the PWK metadata published with this state revision.
func PWKState(state State) pwkpolicy.LiveState { return state.pwk }
