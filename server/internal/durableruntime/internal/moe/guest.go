package moe

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
	"github.com/MoeForge/moejs/node"
	"github.com/MoeForge/moejs/webapi"

	"github.com/dector/pwk/server/internal/askuser"
	"github.com/dector/pwk/server/internal/durableruntime/internal/moe/shell"
	"github.com/dector/pwk/server/internal/durableruntime/internal/moe/sqlstore"
	"github.com/dector/pwk/server/internal/durableruntime/internal/moe/toolfs"
	"github.com/dector/pwk/server/internal/jsbridge"
)

//go:embed boot.js
var bootScript string

// Guest owns one event loop and all of its host resources.
type Guest struct {
	loop           *eventloop.Loop
	call, shutdown moejs.Value
	cancel         context.CancelFunc
	cleanup        func()
}

// Start initializes a guest without starting its event loop.
func (b *Backend) Start(parent context.Context, dataDir string, onEvent func(string) error) (*Guest, error) {
	rt := moejs.NewRuntime(moejs.Options{MemoryLimit: 256 << 20})
	ctx, cancel := context.WithCancel(parent)
	m := &Guest{cancel: cancel}
	fatal := func() { m.loop.Interrupt("embedded engine failure") }
	loop, err := eventloop.New(rt, eventloop.Options{OnError: func(error) { fatal() }})
	if err != nil {
		cancel()
		return nil, err
	}
	m.loop = loop
	client := &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("provider redirects are disabled") }}
	web, err := webapi.Install(loop, webapi.Options{Client: client, Allow: b.allow, Context: ctx})
	if err != nil {
		cancel()
		return nil, err
	}
	cleanupWeb := func() { web.Close(); client.CloseIdleConnections() }
	buffer, err := node.InstallLoop(loop, node.Options{Buffer: true})
	if err != nil {
		cancel()
		cleanupWeb()
		return nil, err
	}
	fs := toolfs.New()
	store := sqlstore.New(dataDir)
	runner := shell.NewRunner(ctx)
	// Only the guest thread touches this map until the loop has stopped.
	const maxShellJobs = 32
	const maxShellOptions = 64 << 10
	jobs := make(map[string]*shell.Job)
	var nextJob uint64
	m.cleanup = func() {
		cancel()
		cleanupWeb()
		loop.Terminate()
		fs.Close()
		runner.Close()
		for id, job := range jobs {
			// Close joined the producer, so draining cannot wait. Remove only
			// unreported spills; paths already returned to the guest stay valid.
			for {
				if _, result := job.Poll(); result != nil {
					if result.SpillPath != "" {
						_ = os.Remove(result.SpillPath)
					}
					break
				}
			}
			delete(jobs, id)
		}
		buffer.Close()
		store.Close()
	}
	globals := map[string]any{
		"process": map[string]any{"env": map[string]string{"PWK_MODEL": b.model, "PWK_PROVIDER_BASE_URL": b.defaultBase, "PWK_PROVIDER_API_KEY": b.apiKey}},
		"hostLog": jsbridge.StringArgs(1, func(a []string) (moejs.Value, error) {
			// The guest uses this for fixed Durable categories. Don't relay SDK logs.
			if strings.HasPrefix(a[0], "Durable report: ") {
				slog.Warn(a[0])
			}
			return moejs.Undefined(), nil
		}),
		"hostAllowedBaseURL": jsbridge.StringArgs(1, func(a []string) (moejs.Value, error) {
			u, err := ParseProviderBase(a[0])
			return rt.FromGo(err == nil && b.hasProvider(u.String()))
		}),
		"hostEmit":   jsbridge.EventHandler(onEvent, fatal),
		"hostFatal":  jsbridge.StringArgs(1, func(_ []string) (moejs.Value, error) { fatal(); return moejs.Undefined(), nil }),
		"hostClosed": jsbridge.StringArgs(0, func(_ []string) (moejs.Value, error) { loop.StopNoWait(); return moejs.Undefined(), nil }),
		"hostRandomHex": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			if len(args) != 1 {
				return moejs.Undefined(), errors.New("expected byte count")
			}
			n, ok := args[0].IsInt32()
			if !ok || n < 0 || n > 65536 {
				return moejs.Undefined(), errors.New("invalid byte count")
			}
			data := make([]byte, n)
			if _, err := rand.Read(data); err != nil {
				return moejs.Undefined(), err
			}
			return moejs.String(hex.EncodeToString(data)), nil
		}),
		"hostValidateQuestions": jsbridge.StringArgs(1, func(a []string) (moejs.Value, error) {
			if err := askuser.Validate(a[0]); err != nil {
				return moejs.String(err.Error()), nil
			}
			return moejs.String(""), nil
		}),
		"hostToolFS":         fs.Native(ctx, loop),
		"hostCodemode":       codemodeNative(ctx, loop),
		"hostCodemodePython": codemodePythonNative(ctx, loop),
		"hostShellStart": jsbridge.StringArgs(3, func(a []string) (moejs.Value, error) {
			if len(jobs) >= maxShellJobs {
				return moejs.String(`{"code":"busy","message":"Too many outstanding shell jobs"}`), nil
			}
			var options *shell.Options
			if len(a[2]) > maxShellOptions || json.Unmarshal([]byte(a[2]), &options) != nil || options == nil {
				return moejs.String(`{"code":"invalid","message":"Invalid shell options"}`), nil
			}
			// Start only schedules work. Process and filesystem I/O run off-loop.
			job, err := runner.Start(a[1], a[0], *options)
			if err != nil {
				return moejs.String(`{"code":"aborted","message":"aborted"}`), nil
			}
			nextJob++
			id := strconv.FormatUint(nextJob, 10)
			jobs[id] = job
			return moejs.String(`{"id":"` + id + `"}`), nil
		}),
		"hostShellPoll": jsbridge.StringArgs(1, func(a []string) (moejs.Value, error) {
			job := jobs[a[0]]
			if job == nil {
				return moejs.String(`{"chunks":[],"result":{"exitCode":0,"code":"aborted","message":"Unknown shell job"}}`), nil
			}
			chunks, result := job.Poll()
			if result != nil {
				delete(jobs, a[0])
				// OS errors can include local paths or environment details.
				switch result.Code {
				case "spawn_error":
					result.Message = "Could not start shell command"
				case "unknown":
					result.Message = "Local shell operation failed"
				}
			}
			if chunks == nil {
				chunks = []shell.Chunk{}
			}
			data, _ := json.Marshal(struct {
				Chunks []shell.Chunk `json:"chunks"`
				Result *shell.Result `json:"result,omitempty"`
			}{chunks, result})
			return moejs.String(string(data)), nil
		}),
		"hostShellCancel": jsbridge.StringArgs(1, func(a []string) (moejs.Value, error) {
			if job := jobs[a[0]]; job != nil {
				job.Cancel()
			}
			return moejs.Undefined(), nil
		}),
		"hostSQL": jsbridge.StringArgs(4, func(a []string) (moejs.Value, error) {
			value, err := store.Call(ctx, a[0], a[1], a[2], a[3])
			if err == nil {
				var data []byte
				data, err = json.Marshal(map[string]any{"value": value})
				if err == nil {
					return moejs.String(string(data)), nil
				}
			}
			data, _ := json.Marshal(map[string]string{"error": err.Error()})
			return moejs.String(string(data)), nil
		}),
	}
	init := func() error {
		for k, v := range globals {
			if err := rt.SetGlobal(k, v); err != nil {
				return err
			}
		}
		boot, err := moejs.CompileScript("moe-host.js", bootScript)
		if err != nil {
			return err
		}
		if _, err := rt.RunScript(boot); err != nil {
			return err
		}
		if err := rt.Load(b.mod); err != nil {
			return err
		}
		var ok bool
		if m.call, ok = rt.Export("call"); !ok || !m.call.IsObject() || !m.call.AsObject().IsCallable() {
			return errors.New("moejs bundle has no callable call export")
		}
		if m.shutdown, ok = rt.Export("shutdown"); !ok || !m.shutdown.IsObject() || !m.shutdown.AsObject().IsCallable() {
			return errors.New("moejs bundle has no callable shutdown export")
		}
		return nil
	}
	if err := init(); err != nil {
		m.cleanup()
		return nil, fmt.Errorf("start moejs guest: %w", err)
	}
	return m, nil
}

// Run holds the event loop open for commands. onExit runs before resources are
// released, so the worker can reject new commands as soon as the loop exits.
func (m *Guest) Run(onExit func()) {
	if err := m.loop.Run(func(*moejs.Runtime) error { _ = m.loop.Hold(); return nil }); err != nil {
		slog.Warn("embedded engine stopped", "error", err)
	}
	onExit()
	m.cleanup()
}

// Invoke calls the guest and decodes its completion on the event loop, without
// exposing JS values to the worker or reordering completions and events.
func Invoke[Reply any](g *Guest, data []byte, done <-chan struct{}, onComplete func(Reply), onInvalid func(error)) error {
	return jsbridge.Invoke(g.loop, g.call, data, done, func(rt *moejs.Runtime, value moejs.Value) error {
		ok, err := rt.Get(value, "ok")
		if err != nil || !ok.IsBool() {
			return errors.New("embedded reply must have a boolean ok field")
		}
		var r Reply
		if err := rt.UnmarshalWith(value, &r, moejs.DecodeOptions{MaxBytes: 8 << 20}); err != nil {
			return err
		}
		onComplete(r)
		return nil
	}, onInvalid)
}

func (m *Guest) Interrupt() { m.cancel(); m.loop.Interrupt("embedded engine stopped") }

func (m *Guest) Shutdown() {
	if !m.loop.RunOnLoop(func(rt *moejs.Runtime) {
		if _, err := rt.CallFunction(m.shutdown, moejs.Undefined()); err != nil {
			m.Interrupt()
		}
	}) {
		m.Interrupt()
	}
}
