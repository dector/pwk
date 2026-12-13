package durable

import (
	"context"
	"time"
)

// DelegationResult is the server-owned child huddle's final tool result.
type DelegationResult struct {
	ChildUID string `json:"childUid,omitempty"`
	Output   string `json:"output"`
	IsError  bool   `json:"isError"`
}

// HandleDelegation connects the optional agent tool to the server's sub-huddles.
func (w *Worker) HandleDelegation(fn func(context.Context, string, string, string) DelegationResult) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.delegate = fn
}

// Caller holds w.mu. Dispatch off the pipe reader: launching and interrupting
// the child both call back into the same Bun process.
func (w *Worker) beginDelegation(p *process, r reply) {
	if r.InvocationID == "" || len(r.InvocationID) > 64 || p.delegations[r.InvocationID] != nil {
		return
	}
	fn := w.delegate
	ctx, cancel := context.WithCancel(w.ctx)
	p.delegations[r.InvocationID] = cancel
	go func() {
		defer cancel()
		defer func() {
			w.mu.Lock()
			delete(p.delegations, r.InvocationID)
			w.mu.Unlock()
		}()
		result := DelegationResult{Output: "Worker tool is unavailable on this server.", IsError: true}
		if fn != nil {
			result = fn(ctx, r.HuddleID, r.DelegationID, r.Prompt)
		}
		// Report even if the request was cancelled, so the parent can settle.
		responseCtx, stop := context.WithTimeout(w.ctx, 10*time.Second)
		defer stop()
		_, _ = w.call(responseCtx, p, command{
			Method: "delegation_result", HuddleID: r.HuddleID, RequestID: r.InvocationID, Delegation: &result,
		})
	}()
}
