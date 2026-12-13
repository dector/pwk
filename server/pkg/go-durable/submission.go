package durable

import "context"

// InputWhenBusy controls how a busy conversation handles input.
type InputWhenBusy string

const (
	// RejectWhenBusy refuses admission if the conversation is busy.
	RejectWhenBusy InputWhenBusy = "reject"
	// SteerWhenBusy steers an active run.
	SteerWhenBusy InputWhenBusy = "steer"
)

// InputWhenIdle controls how an idle conversation handles input.
type InputWhenIdle string

// RejectWhenIdle refuses admission if the conversation is idle.
const RejectWhenIdle InputWhenIdle = "reject"

// InputDraft is the text-only subset of Pi Durable's input submission draft.
// With a zero WhenIdle, WhenBusy may be zero (queue a follow-up) or
// RejectWhenBusy. Steering requires SteerWhenBusy and RejectWhenIdle together.
type InputDraft struct {
	Content   string        `json:"content"`
	RequestID string        `json:"requestId,omitempty"`
	WhenBusy  InputWhenBusy `json:"whenBusy,omitempty"`
	WhenIdle  InputWhenIdle `json:"-"`
}

// SubmissionID is an opaque identifier returned by SubmitInput.
type SubmissionID string

// SubmitInput activates the routed conversation if needed, then admits the
// input and returns its submission ID. It does not wait for the run to settle.
func (w *Worker) SubmitInput(ctx context.Context, id string, config Config, draft InputDraft) (SubmissionID, error) {
	p, err := w.activate(ctx, id, config)
	if err != nil {
		return "", err
	}
	cmd := command{HuddleID: id, Config: &config}
	switch {
	case draft.WhenIdle == "" && (draft.WhenBusy == "" || draft.WhenBusy == RejectWhenBusy):
		cmd.Method, cmd.InputDraft = "submit_input", &draft
	case draft.WhenBusy == SteerWhenBusy && draft.WhenIdle == RejectWhenIdle:
		// Unlike submit_input, steer leaves PWK's autoSendInterrupted unchanged.
		cmd.Method, cmd.RequestID, cmd.Content = "steer", draft.RequestID, draft.Content
	default:
		return "", &Error{Code: "invalid_request", Message: "Invalid input submission draft"}
	}
	r, err := w.call(ctx, p, cmd)
	return SubmissionID(r.SubmissionID), err
}
