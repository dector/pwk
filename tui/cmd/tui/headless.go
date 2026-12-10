package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type headlessOutput struct {
	OK       bool                 `json:"ok"`
	HuddleID string               `json:"huddle_id,omitempty"`
	Reply    *string              `json:"reply,omitempty"`
	Error    *headlessOutputError `json:"error,omitempty"`
}

type headlessOutputError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Keep the original error for the exit status without printing it twice.
type reportedHeadlessError struct{ error }

func (e reportedHeadlessError) Unwrap() error { return e.error }

type headlessRunError struct {
	code string
	error
}

func (e headlessRunError) Unwrap() error { return e.error }

func runHeadlessCommand(options headlessOptions) error {
	uid, reply, err := runHeadless(options)
	if options.jsonOutput {
		output := headlessOutput{OK: err == nil, HuddleID: uid}
		if err == nil {
			output.Reply = &reply
		} else {
			code := "run_failed"
			var failure headlessRunError
			if errors.Is(err, context.Canceled) {
				code = "interrupted"
			} else if errors.As(err, &failure) {
				code = failure.code
			}
			output.Error = &headlessOutputError{Code: code, Message: err.Error()}
		}
		if writeErr := json.NewEncoder(os.Stdout).Encode(output); writeErr != nil {
			return fmt.Errorf("write JSON result: %w", writeErr)
		}
		if err != nil {
			return reportedHeadlessError{err}
		}
		return nil
	}
	if err != nil {
		if uid != "" {
			return fmt.Errorf("headless huddle %s: %w", uid, err)
		}
		return err
	}
	if reply != "" && !strings.HasSuffix(reply, "\n") {
		reply += "\n"
	}
	_, err = fmt.Fprint(os.Stdout, reply)
	return err
}

func runHeadless(options headlessOptions) (string, string, error) {
	fields := strings.Fields(options.prompt)
	if len(fields) == 0 {
		return "", "", headlessRunError{"invalid_prompt", errors.New("-p requires a non-empty prompt")}
	}
	var tuning headlessTuning
	if options.tuning != nil {
		parsed, err := parseHeadlessTuning(*options.tuning)
		if err != nil {
			return "", "", headlessRunError{"configuration_error", err}
		}
		tuning = parsed
	}
	serverURL, config, client, err := loadClientConfig()
	if err != nil {
		return "", "", headlessRunError{"configuration_error", err}
	}
	if fields[0] == "/mode" {
		return "", "", headlessRunError{"invalid_prompt", errors.New("-p takes a prompt, not the /mode command")}
	}
	submit := command{Type: "submit", RequestID: newRequestID(), Content: options.prompt}
	payload, err := json.Marshal(submit)
	if err != nil {
		return "", "", headlessRunError{"invalid_prompt", err}
	}
	if len(payload) > 64<<10 {
		return "", "", headlessRunError{"invalid_prompt", errors.New("prompt exceeds the 64 KiB message limit")}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	cwd, err := os.Getwd()
	if err != nil {
		return "", "", headlessRunError{"create_failed", fmt.Errorf("get working directory: %w", err)}
	}
	h, err := postHuddle(ctx, client, serverURL, createHuddleRequest{
		CWD: cwd, Preset: config.DefaultPreset, Headless: true, ParentUID: options.parentUID,
		Model: tuning.model, ThinkingLevel: tuning.reason,
	})
	if err != nil {
		return "", "", headlessRunError{"create_failed", fmt.Errorf("create headless huddle: %w", err)}
	}
	if h.UID == "" {
		return "", "", headlessRunError{"create_failed", errors.New("server did not return a huddle ID")}
	}
	reply, err := headlessReply(ctx, client, huddleSocketURL(serverURL, h.UID), submit.RequestID, payload)
	return h.UID, reply, err
}

func headlessReply(ctx context.Context, client *http.Client, endpoint, requestID string, payload []byte) (string, error) {
	dialCtx, stopDial := context.WithTimeout(ctx, 10*time.Second)
	conn, _, err := websocket.Dial(dialCtx, endpoint, &websocket.DialOptions{HTTPClient: client})
	stopDial()
	if err != nil {
		return "", fmt.Errorf("connect: %w", err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(16 << 20)
	// Canceling a WebSocket read closes the socket. Keep reading during Ctrl+C
	// so we can send an interrupt and wait briefly for the server to accept it.
	readCtx, stopReading := context.WithCancel(context.WithoutCancel(ctx))
	defer stopReading()
	events := readHeadlessEvents(readCtx, conn)
	baseline, err := startHeadless(ctx, conn, events)
	if err != nil {
		return "", fmt.Errorf("start: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	writeCtx, stopWrite := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	err = conn.Write(writeCtx, websocket.MessageText, payload)
	stopWrite()
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("%w: prompt delivery is unknown; could not interrupt the run: %v", ctx.Err(), err)
		}
		return "", fmt.Errorf("send prompt (delivery unconfirmed): %w", err)
	}
	reply, err := waitForHeadlessReply(ctx, events, requestID, baseline)
	if ctx.Err() != nil {
		if err := interruptHeadless(conn, events); err != nil {
			return "", fmt.Errorf("%w: could not confirm the server interrupted the run: %v", ctx.Err(), err)
		}
		return "", fmt.Errorf("%w: run interrupted", ctx.Err())
	}
	return reply, err
}

type headlessEvent struct {
	frame serverEvent
	err   error
}

func readHeadlessEvents(ctx context.Context, conn *websocket.Conn) <-chan headlessEvent {
	events := make(chan headlessEvent)
	go func() {
		defer close(events)
		for {
			var frame serverEvent
			err := wsjson.Read(ctx, conn, &frame)
			select {
			case events <- headlessEvent{frame, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return events
}

type headlessCommandError struct{ code, message string }

func (e *headlessCommandError) Error() string {
	if e.message == "" {
		return e.code
	}
	return e.message
}

func nextHeadlessEvent(ctx context.Context, events <-chan headlessEvent, requestID string) (serverEvent, error) {
	select {
	case <-ctx.Done():
		return serverEvent{}, ctx.Err()
	case e, ok := <-events:
		if !ok {
			return serverEvent{}, errors.New("server closed the connection")
		}
		if e.err != nil {
			return serverEvent{}, fmt.Errorf("read server event: %w", e.err)
		}
		if e.frame.Type == "error" && (e.frame.RequestID == "" || e.frame.RequestID == requestID) {
			return serverEvent{}, &headlessCommandError{e.frame.Code, e.frame.Message}
		}
		return e.frame, nil
	}
}

func startHeadless(ctx context.Context, conn *websocket.Conn, events <-chan headlessEvent) (uint64, error) {
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	for {
		e, err := nextHeadlessEvent(ctx, events, "")
		if err != nil {
			return 0, err
		}
		if e.Type == "snapshot" {
			break
		}
	}
	id := newRequestID()
	if err := wsjson.Write(ctx, conn, command{Type: "start", RequestID: id}); err != nil {
		return 0, err
	}
	// Wait for both the command ack and the started subscription's snapshot.
	// Sending before the snapshot can race the server's refresh of the huddle.
	var ack, ready bool
	var baseline uint64
	for !ack || !ready {
		e, err := nextHeadlessEvent(ctx, events, id)
		if err != nil {
			return 0, err
		}
		switch {
		case e.Type == "ack" && e.RequestID == id:
			ack = true
		case e.Type == "snapshot" && e.State.Status != "created":
			ready, baseline = true, e.State.FinishedReplyID
		}
	}
	return baseline, nil
}

func waitForHeadlessReply(ctx context.Context, events <-chan headlessEvent, requestID string, baseline uint64) (string, error) {
	var ack, ran bool
	var terminal *chatState
	for !ack || terminal == nil {
		e, err := nextHeadlessEvent(ctx, events, requestID)
		if err != nil {
			return "", err
		}
		switch {
		case e.Type == "ack" && e.RequestID == requestID:
			ack = true
		case e.Type == "update" || e.Type == "snapshot":
			switch e.State.Status {
			case "running":
				ran = true
			case "failed":
				terminal = &e.State
			case "idle":
				if ran || e.State.FinishedReplyID > baseline {
					terminal = &e.State
				}
			}
		}
	}
	if terminal.Status == "failed" {
		if terminal.Error == "" {
			return "", errors.New("the run failed")
		}
		return "", fmt.Errorf("the run failed: %s", terminal.Error)
	}
	if terminal.FinishedReplyID > baseline {
		// The worker projects each entry's messages as "entryId:index".
		prefix := strconv.FormatUint(terminal.FinishedReplyID, 10) + ":"
		var text strings.Builder
		var found bool
		for _, msg := range terminal.Messages {
			if msg.Role == "assistant" && strings.HasPrefix(msg.ID, prefix) {
				text.WriteString(msg.Content)
				found = true
			}
		}
		if found {
			return text.String(), nil
		}
	}
	return "", errors.New("the run ended without a final reply")
}

func interruptHeadless(conn *websocket.Conn, events <-chan headlessEvent) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		id := newRequestID()
		if err := wsjson.Write(ctx, conn, command{Type: "interrupt", RequestID: id}); err != nil {
			return err
		}
		for {
			e, err := nextHeadlessEvent(ctx, events, id)
			if err != nil {
				var problem *headlessCommandError
				if errors.As(err, &problem) && problem.code == "busy" {
					break // A submit may still hold the server's admission lock.
				}
				return err
			}
			if e.Type == "ack" && e.RequestID == id {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
