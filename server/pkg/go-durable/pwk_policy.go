package durable

import (
	"context"

	"github.com/dector/pwk/server/internal/pwkpolicy"
)

// PWKPolicy returns the PWK-specific bindings on this worker.
func (w *Worker) PWKPolicy() pwkpolicy.Operations[Config] {
	return pwkpolicy.Operations[Config]{
		SubmitWithTone: w.submitWithTone,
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

// PWKState returns the PWK metadata published with this state revision.
func PWKState(state State) pwkpolicy.LiveState { return state.pwk }
