package durable

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
	"github.com/MoeForge/moejs/webapi"

	"github.com/dector/pwk/server/internal/jsbridge"
)

// Harness owns one Pi Durable harness and its host runtime.
type Harness struct {
	loop   *eventloop.Loop
	call   moejs.Value
	ctx    context.Context
	cancel context.CancelFunc
	web    *webapi.API

	closeOnce sync.Once
	closeErr  error
}

// Open starts a harness from a trusted bundled adapter. The adapter supplies
// the storage and registry; networking is disabled in this subset.
func Open(ctx context.Context, bundle []byte) (*Harness, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	mod, err := moejs.Compile("durable-guest.js", string(bundle))
	if err != nil {
		return nil, err
	}
	rt := moejs.NewRuntime(moejs.Options{MemoryLimit: 256 << 20})
	loop, err := eventloop.New(rt, eventloop.Options{})
	if err != nil {
		return nil, err
	}
	web, err := webapi.Install(loop, webapi.Options{Allow: func(*http.Request) error {
		return errors.New("networking is disabled for this harness")
	}})
	if err != nil {
		loop.Terminate()
		return nil, err
	}
	lifetime, cancel := context.WithCancel(context.Background())
	h := &Harness{loop: loop, web: web, ctx: lifetime, cancel: cancel}
	if err := h.start(rt, mod); err != nil {
		h.stop()
		return nil, err
	}
	if _, err := invoke[struct{}](ctx, h, request{Method: "open"}); err != nil {
		h.stop()
		return nil, err
	}
	return h, nil
}

const boot = `
// The offline adapter does not depend on regexp cache cleanup.
globalThis.FinalizationRegistry ??= class { register() {} };
globalThis.crypto ??= { getRandomValues(bytes) {
  const hex = hostRandomHex(bytes.byteLength);
  const view = new Uint8Array(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  for (let i = 0; i < view.length; i++) view[i] = parseInt(hex.slice(i*2, i*2+2), 16);
  return bytes;
} };
`

func (h *Harness) start(rt *moejs.Runtime, mod *moejs.Module) error {
	if err := rt.SetGlobal("hostRandomHex", moejs.NativeFunc(randomHex)); err != nil {
		return err
	}
	script, err := moejs.CompileScript("durable-host.js", boot)
	if err != nil {
		return err
	}
	if _, err := rt.RunScript(script); err != nil {
		return err
	}
	if err := rt.Load(mod); err != nil {
		return err
	}
	call, ok := rt.Export("call")
	if !ok || !call.IsObject() || !call.AsObject().IsCallable() {
		return errors.New("durable adapter has no callable call export")
	}
	h.call = call
	go func() {
		defer h.cancel()
		_ = h.loop.Run(func(*moejs.Runtime) error { _ = h.loop.Hold(); return nil })
	}()
	return nil
}

func randomHex(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	if len(args) != 1 {
		return moejs.Undefined(), errors.New("expected random byte count")
	}
	n, ok := args[0].IsInt32()
	if !ok || n < 0 || n > 65536 {
		return moejs.Undefined(), errors.New("invalid random byte count")
	}
	data := make([]byte, n)
	if _, err := rand.Read(data); err != nil {
		return moejs.Undefined(), err
	}
	return moejs.String(hex.EncodeToString(data)), nil
}

func (h *Harness) stop() {
	h.web.Close()
	h.loop.Terminate()
	h.cancel()
}

// Close asks Pi Durable to close its session before stopping the host.
func (h *Harness) Close(ctx context.Context) error {
	h.closeOnce.Do(func() {
		_, h.closeErr = invoke[struct{}](ctx, h, request{Method: "close"})
		h.stop()
	})
	return h.closeErr
}

type request struct {
	Method         string                     `json:"method"`
	Options        *ConversationCreateOptions `json:"options,omitempty"`
	ConversationID ConversationID             `json:"conversationId,omitempty"`
	SubmissionID   SubmissionID               `json:"submissionId,omitempty"`
	Draft          *SubmissionDraft           `json:"draft,omitempty"`
	Query          *EntryQuery                `json:"query,omitempty"`
	Limit          int                        `json:"limit"`
	Cursor         Cursor                     `json:"cursor,omitempty"`
}

func invoke[T any](ctx context.Context, h *Harness, req request) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	data, err := json.Marshal(req)
	if err != nil {
		return zero, err
	}
	type response struct {
		Value T      `json:"value"`
		Error string `json:"error"`
	}
	result := make(chan response, 1)
	done, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(h.ctx, cancel)
	defer stop()
	err = jsbridge.Invoke(h.loop, h.call, data, done.Done(), func(rt *moejs.Runtime, value moejs.Value) error {
		var reply response
		if err := rt.UnmarshalWith(value, &reply, moejs.DecodeOptions{MaxBytes: 8 << 20}); err != nil {
			return err
		}
		result <- reply
		return nil
	}, func(error) { h.loop.Interrupt("invalid durable adapter completion") })
	if err != nil {
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		return zero, err
	}
	select {
	case reply := <-result:
		if reply.Error != "" {
			return zero, fmt.Errorf("%s: %s", req.Method, reply.Error)
		}
		return reply.Value, nil
	case <-h.ctx.Done():
		return zero, errors.New("durable adapter stopped")
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}
