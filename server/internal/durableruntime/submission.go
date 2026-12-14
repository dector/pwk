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

// SubmissionID is an opaque identifier for an admitted submission.
type SubmissionID string

// Submission is an admission receipt, not a run result.
type Submission struct {
	id SubmissionID
}

// ID returns the admitted submission's ID.
func (s Submission) ID() SubmissionID { return s.id }

// Submit admits input without waiting for the run to settle.
func (c *Conversation) Submit(ctx context.Context, draft InputDraft) (Submission, error) {
	return c.submit(ctx, wireInputDraft{InputDraft: draft})
}

type wireInputDraft struct {
	InputDraft
	Handoff bool `json:"handoff,omitempty"`
}

func (c *Conversation) submit(ctx context.Context, draft wireInputDraft) (Submission, error) {
	cmd := command{HuddleID: c.routeID, Config: &c.config, conversationIdentity: c.identity}
	switch {
	case draft.WhenIdle == "" && (draft.WhenBusy == "" || draft.WhenBusy == RejectWhenBusy):
		cmd.Method, cmd.InputDraft = "submit_input", &draft
	case !draft.Handoff && draft.WhenBusy == SteerWhenBusy && draft.WhenIdle == RejectWhenIdle:
		// Unlike submit_input, steer leaves PWK's autoSendInterrupted unchanged.
		cmd.Method, cmd.RequestID, cmd.Content = "steer", draft.RequestID, draft.Content
	default:
		return Submission{}, &Error{Code: "invalid_request", Message: "Invalid input submission draft"}
	}
	r, err := c.worker.call(ctx, c.process, cmd)
	return Submission{id: SubmissionID(r.SubmissionID)}, err
}

// SubmitInput activates the routed conversation if needed, then admits the
// input and returns its submission ID. It does not wait for the run to settle.
func (w *Worker) SubmitInput(ctx context.Context, id string, config Config, draft InputDraft) (SubmissionID, error) {
	c, err := w.OpenConversation(ctx, id, config)
	if err != nil {
		return "", err
	}
	s, err := c.Submit(ctx, draft)
	return s.ID(), err
}
