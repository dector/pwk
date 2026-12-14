package durable

import (
	"context"
	"time"
)

// DelegationResult is the result of a server-owned huddle tool.
type DelegationResult struct {
	ChildUID  string `json:"childUid,omitempty"`
	Output    string `json:"output"`
	IsError   bool   `json:"isError"`
	Retryable bool   `json:"retryable,omitempty"` // A handoff failed before any destination could be created.
}

// HandleDelegation connects the optional agent tool to the server's sub-huddles.
func (w *Worker) HandleDelegation(fn func(context.Context, string, string, string) DelegationResult) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.delegate = fn
}

// HandleHandoff connects the run-scoped handoff tool to server huddle creation.
func (w *Worker) HandleHandoff(fn func(context.Context, string, string, string) DelegationResult) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.createHandoff = fn
}

// Caller holds w.mu. Dispatch off the pipe reader: launching and interrupting
// the child both call back into the same Bun process.
func (w *Worker) beginDelegation(p *process, r reply) {
	if r.InvocationID == "" || len(r.InvocationID) > 64 || p.delegations[r.InvocationID] != nil {
		return
	}
	fn, argument, unavailable := w.delegate, r.DelegationID, "Worker tool is unavailable on this server."
	if r.Event == "create_handoff" {
		fn, argument, unavailable = w.createHandoff, r.Title, "Handoff tool is unavailable on this server."
	}
	ctx, cancel := context.WithCancel(w.ctx)
	p.delegations[r.InvocationID] = cancel
	go func() {
		defer cancel()
		defer func() {
			w.mu.Lock()
			delete(p.delegations, r.InvocationID)
			w.mu.Unlock()
		}()
		result := DelegationResult{Output: unavailable, IsError: true}
		if fn != nil {
			result = fn(ctx, r.HuddleID, argument, r.Prompt)
		}
		// Report even if the request was cancelled, so the parent can settle.
		responseCtx, stop := context.WithTimeout(w.ctx, 10*time.Second)
		defer stop()
		_, _ = w.call(responseCtx, p, command{
			Method: "delegation_result", HuddleID: r.HuddleID, RequestID: r.InvocationID, Delegation: &result,
		})
	}()
}

// SubmitHandoff admits input with a run-scoped grant for PWK's handoff tool.
func SubmitHandoff(ctx context.Context, c *Conversation, draft InputDraft) (Submission, error) {
	return c.submit(ctx, wireInputDraft{InputDraft: draft, Handoff: true})
}
