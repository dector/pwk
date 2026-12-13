package durable

import "context"

// InputWhenBusy controls how a busy conversation handles input.
type InputWhenBusy string

// RejectWhenBusy refuses admission if the conversation is busy.
const RejectWhenBusy InputWhenBusy = "reject"

// InputDraft is the text-only subset of Pi Durable's input submission draft.
// A zero WhenBusy leaves the behavior to Pi Durable (queue a follow-up).
type InputDraft struct {
	Content   string        `json:"content"`
	RequestID string        `json:"requestId,omitempty"`
	WhenBusy  InputWhenBusy `json:"whenBusy,omitempty"`
}

// SubmitInput activates the routed conversation if needed, then admits the
// input and returns its submission ID. It does not wait for the run to settle.
func (w *Worker) SubmitInput(ctx context.Context, id string, config Config, draft InputDraft) (string, error) {
	p, err := w.activate(ctx, id, config)
	if err != nil {
		return "", err
	}
	r, err := w.call(ctx, p, command{Method: "submit_input", HuddleID: id, Config: &config, InputDraft: &draft})
	return r.SubmissionID, err
}
