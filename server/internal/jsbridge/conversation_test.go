package jsbridge_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
	"github.com/MoeForge/moejs/webapi"

	"github.com/dector/pwk/server/internal/jsbridge"
)

// Run the same bridge as PWK, but with no PWK worker, provider, or SQLite.
func TestMoeBridgePiDurableConversation(t *testing.T) {
	bun, err := exec.LookPath("bun")
	if err != nil {
		t.Skip("bun is required to bundle the Pi Durable fixture")
	}
	worker := filepath.Join("..", "..", "..", "worker")
	if _, err := os.Stat(filepath.Join(worker, "node_modules", "@earendil-works", "pi-durable", "package.json")); errors.Is(err, os.ErrNotExist) {
		t.Skip("install the worker's JS dependencies to run the Pi Durable fixture")
	} else if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	bundle := filepath.Join(t.TempDir(), "guest.js")
	build := exec.CommandContext(ctx, bun, "--no-env-file", "build", "moejs/testdata/conversation.js", "--target=browser", "--format=esm", "--outfile", bundle)
	build.Dir = worker
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("bundle fixture: %v\n%s", err, output)
	}
	source, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatal(err)
	}
	mod, err := moejs.Compile("conversation.js", string(source))
	if err != nil {
		t.Fatal(err)
	}
	rt := moejs.NewRuntime(moejs.Options{})
	loop, err := eventloop.New(rt, eventloop.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(loop.Terminate)
	web, err := webapi.Install(loop, webapi.Options{Context: ctx, Allow: func(*http.Request) error {
		return errors.New("the Pi Durable fixture must stay offline")
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(web.Close)
	done := make(chan struct{})
	loopResult := make(chan error, 1)
	events := make(chan string, 1)
	invalid := func() { loop.Interrupt("invalid test guest event") }
	if err := rt.SetGlobal("hostEmit", jsbridge.EventHandler(func(data string) error {
		select {
		case events <- data:
			return nil
		default:
			return errors.New("unexpected extra event")
		}
	}, invalid)); err != nil {
		t.Fatal(err)
	}
	// Test-only shims for an in-memory conversation with no secrets or tools.
	boot, err := moejs.CompileScript("fixture-host.js", `
		globalThis.FinalizationRegistry ??= class { register() {} };
		globalThis.crypto ??= { getRandomValues(bytes) {
			for (let i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256);
			return bytes;
		} };
	`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RunScript(boot); err != nil {
		t.Fatal(err)
	}
	if err := rt.Load(mod); err != nil {
		t.Fatal(err)
	}
	call, ok := rt.Export("call")
	if !ok || !call.IsObject() || !call.AsObject().IsCallable() {
		t.Fatal("guest has no callable call export")
	}
	go func() {
		loopResult <- loop.Run(func(*moejs.Runtime) error { _ = loop.Hold(); return nil })
		close(done)
	}()

	type result struct {
		ConversationID int    `json:"conversationId"`
		EntryID        int    `json:"entryId"`
		Text           string `json:"text"`
		Error          string `json:"error"`
	}
	invoke := func(request map[string]any) result {
		t.Helper()
		data, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		results := make(chan result, 1)
		invalid := make(chan error, 1)
		err = jsbridge.Invoke(loop, call, data, ctx.Done(), func(rt *moejs.Runtime, value moejs.Value) error {
			var r result
			if err := rt.UnmarshalWith(value, &r, moejs.DecodeOptions{MaxBytes: 1024}); err != nil {
				return err
			}
			select {
			case results <- r:
				return nil
			default:
				return errors.New("extra command completion")
			}
		}, func(err error) {
			select {
			case invalid <- err:
			default:
			}
		})
		if err != nil {
			t.Fatalf("invoke %s: %v", request["action"], err)
		}
		select {
		case r := <-results:
			if r.Error != "" {
				t.Fatalf("guest %s: %s", request["action"], r.Error)
			}
			return r
		case err := <-invalid:
			t.Fatalf("invalid completion: %v", err)
		case <-done:
			t.Fatalf("guest stopped: %v", <-loopResult)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		return result{}
	}

	const text = "Offline round trip: déjà vu 🐝\n"
	opened := invoke(map[string]any{"action": "open"})
	if opened.ConversationID == 0 {
		t.Fatal("open returned no conversation ID")
	}
	appended := invoke(map[string]any{"action": "append", "conversationId": opened.ConversationID, "text": text})
	if appended.EntryID == 0 {
		t.Fatal("append returned no entry ID")
	}
	select {
	case data := <-events:
		var event result
		if err := json.Unmarshal([]byte(data), &event); err != nil || event.EntryID != appended.EntryID {
			t.Fatalf("unexpected guest event: %q (%v)", data, err)
		}
	default:
		t.Fatal("append produced no guest event")
	}
	read := invoke(map[string]any{"action": "read", "conversationId": opened.ConversationID, "entryId": appended.EntryID})
	if read.Text != text {
		t.Fatalf("read %q, want %q", read.Text, text)
	}
	invoke(map[string]any{"action": "close"})
}
