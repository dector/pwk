package moe

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"

	"github.com/dector/pwk/server/internal/jsbridge"
)

const (
	codemodeMaxVMs   = 2
	codemodeMemory   = 64 << 20
	codemodeTurnTime = time.Second
	codemodeMaxInput = 8 << 20
	codemodeMaxCode  = 256 << 10
	codemodeMaxOut   = 24 << 20
	codemodeMaxItems = 105_000
)

// Only the guest loop touches the session table. Each session runs off-loop,
// with one turn at a time; cancellation only calls the runtime's Interrupt.
func codemodeNative(ctx context.Context, loop *eventloop.Loop) moejs.NativeFunc {
	sessions := make(map[string]*codemodeSession)
	return jsbridge.StringArgs(5, func(args []string) (moejs.Value, error) {
		op, id, input, source, bootstrap := args[0], args[1], args[2], args[3], args[4]
		session := sessions[id]
		if op == "stop" {
			if session != nil {
				session.cancel()
				if !session.busy {
					delete(sessions, id)
				}
			}
			return moejs.Undefined(), nil
		}
		if len(input) > codemodeMaxInput || len(source) > codemodeMaxCode || len(bootstrap) > codemodeMaxCode {
			return moejs.Undefined(), errors.New("Codemode input limit exceeded")
		}
		switch op {
		case "start":
			if session != nil || len(sessions) >= codemodeMaxVMs {
				return moejs.Undefined(), errors.New("No Codemode sandbox available")
			}
			child, cancel := context.WithCancel(ctx)
			session = &codemodeSession{ctx: child, cancel: cancel}
			sessions[id] = session
		case "deliver":
			if session == nil || session.busy || session.ctx.Err() != nil {
				return moejs.Undefined(), errors.New("Codemode sandbox is not waiting for a result")
			}
		default:
			return moejs.Undefined(), errors.New("Unknown Codemode operation")
		}
		session.busy = true
		promise, settle := loop.NewPromise()
		go func() {
			var err error
			if op == "start" {
				err = session.start(input, source, bootstrap)
			} else {
				err = session.runTurn(func() error { return session.call("deliver", moejs.String(input)) })
			}
			if err != nil {
				// Discard partial messages from a failed VM turn. In particular,
				// do not dispatch calls queued by a script that ran out of budget.
				session.messages = nil
				session.cancel()
				// An InterruptedError returned to NewPromise stops the guest
				// loop instead of rejecting the promise. Never pass an error
				// carrying sandbox runtime state across the bridge.
				err = codemodeTurnError(err)
			}
			output, _ := json.Marshal(session.messages)
			session.messages = nil
			session.bytes = 0
			settle(func(*moejs.Runtime) (moejs.Value, error) {
				session.busy = false
				if session.ctx.Err() != nil {
					delete(sessions, id)
				}
				return moejs.String(string(output)), err
			})
		}()
		return promise, nil
	})
}

func codemodeTurnError(err error) error {
	switch {
	case errors.Is(err, moejs.ErrMemoryLimit):
		return errors.New("Codemode memory limit exceeded")
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("Codemode turn time limit exceeded")
	case errors.Is(err, context.Canceled):
		return errors.New("Codemode turn canceled")
	default:
		return errors.New(err.Error())
	}
}

type codemodeSession struct {
	ctx      context.Context
	cancel   context.CancelFunc
	busy     bool // guest loop only
	runtime  *moejs.Runtime
	api      moejs.Value
	messages []json.RawMessage
	bytes    int
}

func (s *codemodeSession) start(input, source, bootstrap string) error {
	// No Node, web API, event loop, filesystem, SQL, or shell bindings.
	// The native emitter is passed to the trusted prelude as an argument,
	// not installed on the global object alongside model-written code.
	s.runtime = moejs.NewRuntime(moejs.Options{
		MutableIntrinsics: true, DisableDynamicCode: true, TimeZone: time.UTC, MemoryLimit: codemodeMemory,
	})
	return s.runTurn(func() error {
		prelude, err := moejs.CompileScript("codemode-prelude.js", bootstrap)
		if err != nil {
			return err
		}
		init, err := s.runtime.RunScript(prelude)
		if err != nil {
			return err
		}
		emit := s.runtime.Function("emit", 1, jsbridge.StringArgs(1, func(a []string) (moejs.Value, error) {
			if len(s.messages) >= codemodeMaxItems || len(a[0]) > codemodeMaxOut-s.bytes {
				s.runtime.Interrupt("Codemode message limit exceeded")
				return moejs.Undefined(), errors.New("Codemode message limit exceeded")
			}
			s.bytes += len(a[0])
			s.messages = append(s.messages, json.RawMessage(a[0]))
			return moejs.Undefined(), nil
		}))
		s.api, err = s.runtime.CallFunction(init, moejs.Undefined(), emit, moejs.String(input))
		if err != nil {
			return err
		}
		// The Go session holds the API (and through it, pending sandbox
		// promises) across turns. Include it in the runtime's heap accounting.
		s.runtime.AddLiveRoots(func(add func(moejs.Value)) { add(s.api) })
		// Keep the implementation and limit identity separate from QuickJS's.
		// Update the moejs version here when the dependency changes.
		fingerprint := fmt.Sprintf("pwk-moe-codemode-v2 moejs/0.2.0-alpha.1 %x heap=%d turn=%s",
			sha256.Sum256([]byte(bootstrap)), codemodeMemory, codemodeTurnTime)
		started, _ := json.Marshal(map[string]string{"type": "started", "fingerprint": fingerprint})
		s.messages = append(s.messages, started)
		program, err := moejs.CompileScript("codemode.js", "(async () => {"+source+"\n})")
		if err != nil {
			failure, _ := json.Marshal(map[string]string{"name": "SyntaxError", "message": err.Error()})
			result, _ := json.Marshal(map[string]any{"type": "done", "ok": false, "error": string(failure)})
			s.messages = append(s.messages, result)
			return nil
		}
		fn, err := s.runtime.RunScript(program)
		if err != nil {
			return err
		}
		return s.call("run", fn)
	})
}

func (s *codemodeSession) call(method string, args ...moejs.Value) error {
	fn, err := s.runtime.Get(s.api, method)
	if err != nil {
		return err
	}
	_, err = s.runtime.CallFunction(fn, s.api, args...)
	return err
}

func (s *codemodeSession) runTurn(run func() error) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(s.ctx, codemodeTurnTime)
	defer cancel()
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		s.runtime.Interrupt(ctx.Err())
		close(interrupted)
	})
	err := run()
	if err == nil {
		// moejs drains promise jobs after each call. Check for stalling only
		// once the work queued by run/deliver has therefore drained.
		err = s.call("idle")
	}
	if !stop() {
		<-interrupted
		return ctx.Err()
	}
	return err
}
