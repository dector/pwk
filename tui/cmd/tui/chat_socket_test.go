package main

import (
	"context"
	"testing"
	"time"

	"github.com/dector/pwk/api"
)

func TestSocketStateEventRevisionGate(t *testing.T) {
	for _, tc := range []struct {
		name       string
		kind       string
		revision   uint64
		ready      bool
		wantAccept bool
	}{
		{"update before snapshot", "update", 11, false, false},
		{"stale update", "update", 9, true, false},
		{"duplicate update", "update", 10, true, false},
		{"newer update", "update", 11, true, true},
		{"snapshot before ready", "snapshot", 0, false, true},
		{"snapshot with older revision", "snapshot", 9, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &chatScreen{
				conn: &pwkapi.ChatConn{}, ready: tc.ready, revision: 10,
				state: chatState{Status: "idle", FinishedReplyID: 2}, notice: "Waiting",
			}
			m := model{chat: c}
			e := serverEvent{Type: tc.kind, Revision: tc.revision, State: chatState{Status: "error", FinishedReplyID: 3}}
			_, cmd := m.updateSocket(socketEvent{event: e})
			if cmd == nil {
				t.Fatal("expected the next socket read even when the frame is ignored")
			}
			if tc.wantAccept {
				if !c.ready || c.revision != e.Revision || c.state.Status != e.State.Status || c.state.FinishedReplyID != e.State.FinishedReplyID || c.notice != "" {
					t.Fatalf("frame not applied: ready=%v revision=%d status=%q reply=%d notice=%q", c.ready, c.revision, c.state.Status, c.state.FinishedReplyID, c.notice)
				}
			} else if c.ready != tc.ready || c.revision != 10 || c.state.Status != "idle" || c.state.FinishedReplyID != 2 || c.notice != "Waiting" {
				t.Fatalf("ignored frame changed chat: ready=%v revision=%d status=%q reply=%d notice=%q", c.ready, c.revision, c.state.Status, c.state.FinishedReplyID, c.notice)
			}
		})
	}
}

func TestSocketSnapshotAndReplyCompletion(t *testing.T) {
	// Use a placeholder connection: inspect the scheduled work without running I/O.
	c := &chatScreen{
		conn: &pwkapi.ChatConn{}, ctx: context.Background(),
		huddle: huddle{wireHuddle: wireHuddle{UID: "chat", Lifecycle: "started", CWD: "/workspace"}},
		queue:  queueSummary{Count: 1}, queueView: &queueView{},
	}
	t.Cleanup(c.queueView.stop)
	t.Cleanup(c.git.stop)
	m := model{chat: c, client: testAPIClient(t, "http://localhost"), terminalBlurred: true}

	m.updateSocket(socketEvent{event: serverEvent{
		Type: "snapshot", Revision: 1, State: chatState{Status: "running", FinishedReplyID: 4},
	}})
	queueRequest := c.queueView.request
	if queueRequest == nil || c.seenReplyID != 4 || c.followFinishedID != 0 {
		t.Fatalf("snapshot: queue refresh=%v seen reply=%d followed reply=%d", queueRequest != nil, c.seenReplyID, c.followFinishedID)
	}
	if !c.composerBusy() {
		t.Fatal("running snapshot did not mark the composer busy")
	}

	c.steerUntil = time.Now().Add(time.Minute)
	m.updateSocket(socketEvent{event: serverEvent{
		Type: "update", Revision: 2, State: chatState{Status: "idle", FinishedReplyID: 5},
	}})
	if c.queueView.request != queueRequest || c.seenReplyID != 4 || c.followFinishedID != 5 {
		t.Fatalf("update: queue refresh replaced=%v seen reply=%d followed reply=%d", c.queueView.request != queueRequest, c.seenReplyID, c.followFinishedID)
	}
	if !c.steerRunEnded || c.git.request != 1 || c.composerBusy() {
		t.Fatalf("reply completion: steer ended=%v git requests=%d busy=%v", c.steerRunEnded, c.git.request, c.composerBusy())
	}
}

func TestSocketAckPreservesUnrelatedAndEditedDrafts(t *testing.T) {
	const submitted = "original prompt"
	const edited = "edited prompt"
	const requestID = "submit-1"
	for _, tc := range []struct {
		name, ackID, draft, wantDraft string
		wantPending                   bool
	}{
		{"unrelated ack", "other", submitted, submitted, true},
		{"matching ack with edited draft", requestID, edited, edited, false},
		{"matching ack with unchanged draft", requestID, submitted, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pending := &command{wireCommand: wireCommand{Type: "submit", RequestID: requestID, Content: submitted}}
			c := &chatScreen{conn: &pwkapi.ChatConn{}, pending: pending, draft: tc.draft, cursor: len(tc.draft), notice: "Sending"}
			m := model{chat: c}
			m.updateSocket(socketEvent{event: serverEvent{Type: "ack", RequestID: tc.ackID}})

			wantPending, wantNotice := pending, "Sending"
			if !tc.wantPending {
				wantPending, wantNotice = nil, "Accepted"
			}
			if c.pending != wantPending || c.notice != wantNotice {
				t.Errorf("pending=%+v notice=%q; want pending=%+v notice=%q", c.pending, c.notice, wantPending, wantNotice)
			}
			if c.draft != tc.wantDraft || c.cursor != len(tc.wantDraft) {
				t.Errorf("draft=%q cursor=%d; want draft=%q cursor=%d", c.draft, c.cursor, tc.wantDraft, len(tc.wantDraft))
			}
		})
	}
}

func TestSocketErrorPendingRequest(t *testing.T) {
	const requestID = "request-1"
	const draft = "text to preserve"
	for _, tc := range []struct {
		name, commandType, errorID, code string
		wantPending, wantRetry           bool
	}{
		{"uncertain failure", "submit", requestID, "timeout", true, true},
		{"definitive rejection", "submit", requestID, "invalid_request", false, false},
		{"unrelated rejection", "submit", "other", "invalid_request", true, false},
		{"shell timeout is not retried", "shell", requestID, "timeout", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pending := &command{wireCommand: wireCommand{Type: tc.commandType, RequestID: requestID, Content: draft}}
			c := &chatScreen{conn: &pwkapi.ChatConn{}, pending: pending, draft: draft, cursor: len(draft)}
			m := model{chat: c}
			m.updateSocket(socketEvent{event: serverEvent{Type: "error", RequestID: tc.errorID, Code: tc.code, Message: "failed"}})

			if tc.wantPending {
				if c.pending != pending || c.pending.RequestID != requestID {
					t.Errorf("pending=%+v; want original request %q", c.pending, requestID)
				}
			} else if c.pending != nil {
				t.Errorf("pending=%+v; want nil", c.pending)
			}
			wantNotice := tc.code + ": failed"
			if tc.wantRetry {
				wantNotice += " · Alt+R retry original request"
			}
			if c.notice != wantNotice {
				t.Errorf("notice=%q; want %q", c.notice, wantNotice)
			}
			if c.draft != draft || c.cursor != len(draft) {
				t.Errorf("draft=%q cursor=%d; want draft=%q cursor=%d", c.draft, c.cursor, draft, len(draft))
			}
		})
	}
}

func TestPreviewPromptUsesNormalAcknowledgement(t *testing.T) {
	const prompt = "first prompt"
	c := &chatScreen{
		conn: &pwkapi.ChatConn{}, ready: true,
		huddle: huddle{wireHuddle: wireHuddle{Lifecycle: "created"}},
		draft:  prompt, cursor: len(prompt),
	}
	m := model{chat: c}
	if cmd := c.sendChatInput("enter", c.draft, false); cmd == nil || c.pending == nil || c.pending.Type != "submit" || !c.pending.startsHuddle || c.draft != prompt {
		t.Fatalf("expected a plain prompt with its draft intact, got %+v, draft %q", c.pending, c.draft)
	}
	m.applySocketError(serverEvent{RequestID: c.pending.RequestID, Code: "configuration", Message: "startup failed"})
	if c.pending != nil || c.draft != prompt {
		t.Fatalf("startup failure should keep the draft, got pending %+v, draft %q", c.pending, c.draft)
	}
	c.writing = false
	if cmd := c.sendChatInput("enter", c.draft, false); cmd == nil {
		t.Fatal("expected to be able to send again after startup failed")
	}
	m.applySocketAck(serverEvent{RequestID: c.pending.RequestID})
	if c.pending != nil || c.draft != "" {
		t.Fatalf("acknowledgment should clear the sent draft, got pending %+v, draft %q", c.pending, c.draft)
	}
}

func TestPreviewForwardsToolAliasesWithoutStarting(t *testing.T) {
	for _, input := range []string{"/t +codemode_js", "/tool -read"} {
		c := &chatScreen{
			conn: &pwkapi.ChatConn{}, ready: true,
			huddle: huddle{wireHuddle: wireHuddle{Lifecycle: "created"}},
		}
		if cmd := c.sendChatInput("enter", input, false); cmd == nil || c.pending == nil || c.pending.Type != "submit" || c.pending.Content != input || c.pending.startsHuddle {
			t.Fatalf("%s: expected tool command without starting, got %+v (notice %q)", input, c.pending, c.notice)
		}
	}
}

func TestPreviewCanOptIntoCodemode(t *testing.T) {
	const input = "/+tool codemode_js"
	c := &chatScreen{
		conn: &pwkapi.ChatConn{}, ready: true,
		huddle: huddle{wireHuddle: wireHuddle{Lifecycle: "created"}},
		draft:  input, cursor: len(input),
	}
	if cmd := c.sendChatInput("enter", input, false); cmd == nil || c.pending == nil || c.pending.Type != "add_tool" || c.pending.Tool != "codemode_js" || c.pending.startsHuddle {
		t.Fatalf("expected opt-in without starting, got %+v (notice %q)", c.pending, c.notice)
	}
}
