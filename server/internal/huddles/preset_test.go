package huddles

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

type presetTestEngine struct {
	Engine
	defaults   durable.Config
	advertised string
	prepared   []durable.Config
	prepareErr error
}

func (e *presetTestEngine) AdvertisedDefaultModel(context.Context) (string, error) {
	return e.advertised, nil
}

func (e *presetTestEngine) Preview(context.Context, string) (durable.Config, error) {
	return e.defaults, nil
}

func (e *presetTestEngine) Prepare(_ context.Context, _ string, config durable.Config) error {
	e.prepared = append(e.prepared, config)
	return e.prepareErr
}

func TestTogglePreviewPreset(t *testing.T) {
	ctx := context.Background()
	cwd := t.TempDir()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bare := durable.Config{Provider: "pwk", BaseURL: "http://example.test/v1", CWD: cwd, Mode: "mini", Model: "default-model", Tools: []string{}, Skills: []string{}, ThinkingLevel: "off"}
	huddle, err := store.Create(ctx, "test", cwd, bare)
	if err != nil {
		t.Fatal(err)
	}
	e := &presetTestEngine{defaults: bare, advertised: "ruta-model"}
	h := &Chat{store: store, engine: e, preparing: make(map[string]bool)}
	toggle := func(id, wantError string) Huddle {
		t.Helper()
		var reply any
		h.processCommand(ctx, huddle.UID, chatCommand{Type: "toggle_preset", RequestID: id}, func(frame any) { reply = frame })
		if wantError == "" {
			if _, ok := reply.(ackFrame); !ok {
				t.Fatalf("toggle returned %+v", reply)
			}
		} else if frame, ok := reply.(errorFrame); !ok || frame.Code != wantError {
			t.Fatalf("toggle returned %+v, want %s", reply, wantError)
		}
		saved, err := store.Get(ctx, huddle.UID)
		if err != nil {
			t.Fatal(err)
		}
		if len(saved.Notices) != 0 {
			t.Fatalf("toggle created visible notices: %+v", saved.Notices)
		}
		return saved
	}
	if preset := previewPreset(huddle); preset != "Bare" {
		t.Fatalf("initial preset = %q", preset)
	}
	basic := bare
	basic.Mode, basic.Model, basic.ThinkingLevel = "normal", "ruta-model", "medium"
	basic.Tools = []string{"read", "bash", "edit", "write", "codemode_js", "codemode_py", "web_search", "web_fetch"}
	assertPreset := func(saved Huddle, label string, config durable.Config) {
		t.Helper()
		if !reflect.DeepEqual(*saved.Config, config) || previewPreset(saved) != label || saved.Lifecycle != "created" {
			t.Fatalf("expected %s preview with %+v, got %q with %+v", label, config, previewPreset(saved), saved.Config)
		}
	}
	e.prepareErr = &durable.Error{Code: "configuration", Message: "model not available"}
	assertPreset(toggle("failed", "configuration"), "Bare", bare)
	e.prepareErr = nil
	assertPreset(toggle("to-basic", ""), "Basic", basic)
	assertPreset(toggle("to-basic", ""), "Basic", basic)
	assertPreset(toggle("to-bare", ""), "Bare", bare)
	assertPreset(toggle("to-basic", ""), "Bare", bare)
	if len(e.prepared) != 3 {
		t.Fatalf("expected one preparation per new request, got %d", len(e.prepared))
	}
	if _, err := store.Start(ctx, huddle.UID, bare); err != nil {
		t.Fatal(err)
	}
	started := toggle("after-start", "config_frozen")
	if started.Lifecycle != "started" || !reflect.DeepEqual(*started.Config, bare) || previewPreset(started) != "" {
		t.Fatalf("toggle changed the started huddle: %+v", started)
	}
}
