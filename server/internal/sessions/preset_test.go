package sessions

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"pwk/server/internal/engine"
)

type presetTestEngine struct {
	engine.Engine
	defaults   engine.Config
	prepared   []engine.Config
	prepareErr error
}

func (e *presetTestEngine) Preview(context.Context, string) (engine.Config, error) {
	return e.defaults, nil
}

func (e *presetTestEngine) Prepare(_ context.Context, _ string, config engine.Config) error {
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
	bare := engine.Config{Provider: "pwk", BaseURL: "http://example.test/v1", CWD: cwd, Mode: "mini", Model: "default-model", Tools: []string{}, Skills: []string{}, ThinkingLevel: "off"}
	session, err := store.Create(ctx, "test", cwd, bare)
	if err != nil {
		t.Fatal(err)
	}
	e := &presetTestEngine{defaults: bare}
	h := &Chat{store: store, engine: e, preparing: make(map[string]bool)}
	toggle := func(id, wantError string) Session {
		t.Helper()
		var reply any
		h.processCommand(ctx, session.UID, chatCommand{Type: "toggle_preset", RequestID: id}, func(frame any) { reply = frame })
		if wantError == "" {
			if _, ok := reply.(ackFrame); !ok {
				t.Fatalf("toggle returned %+v", reply)
			}
		} else if frame, ok := reply.(errorFrame); !ok || frame.Code != wantError {
			t.Fatalf("toggle returned %+v, want %s", reply, wantError)
		}
		saved, err := store.Get(ctx, session.UID)
		if err != nil {
			t.Fatal(err)
		}
		if len(saved.Notices) != 0 {
			t.Fatalf("toggle created visible notices: %+v", saved.Notices)
		}
		return saved
	}
	if preset := previewPreset(session); preset != "Bare" {
		t.Fatalf("initial preset = %q", preset)
	}
	basic := bare
	basic.Mode, basic.Model, basic.ThinkingLevel = "normal", "sol", "medium"
	basic.Tools = []string{"read", "bash", "edit", "write"}
	assertPreset := func(saved Session, label string, config engine.Config) {
		t.Helper()
		if !reflect.DeepEqual(*saved.Config, config) || previewPreset(saved) != label || saved.Lifecycle != "created" {
			t.Fatalf("expected %s preview with %+v, got %q with %+v", label, config, previewPreset(saved), saved.Config)
		}
	}
	e.prepareErr = &engine.Error{Code: "configuration", Message: "model not available"}
	assertPreset(toggle("failed", "configuration"), "Bare", bare)
	e.prepareErr = nil
	assertPreset(toggle("to-basic", ""), "Basic", basic)
	assertPreset(toggle("to-basic", ""), "Basic", basic)
	assertPreset(toggle("to-bare", ""), "Bare", bare)
	assertPreset(toggle("to-basic", ""), "Bare", bare)
	if len(e.prepared) != 3 {
		t.Fatalf("expected one preparation per new request, got %d", len(e.prepared))
	}
	if _, err := store.Start(ctx, session.UID, bare); err != nil {
		t.Fatal(err)
	}
	started := toggle("after-start", "config_frozen")
	if started.Lifecycle != "started" || !reflect.DeepEqual(*started.Config, bare) || previewPreset(started) != "" {
		t.Fatalf("toggle changed the started session: %+v", started)
	}
}
