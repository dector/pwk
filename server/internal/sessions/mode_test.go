package sessions

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pwk/server/internal/engine"
)

func writeModeTestFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverInstructions(t *testing.T) {
	base, home := t.TempDir(), t.TempDir()
	repo := filepath.Join(base, "repo")
	cwd := filepath.Join(repo, "nested")
	writeModeTestFile(t, filepath.Join(home, "AGENTS.md"), "home guidance")
	writeModeTestFile(t, filepath.Join(base, "AGENTS.md"), "outside guidance")
	writeModeTestFile(t, filepath.Join(repo, ".git"), "gitdir: /worktrees/repo")
	writeModeTestFile(t, filepath.Join(repo, "AGENTS.md"), "root guidance")
	writeModeTestFile(t, filepath.Join(cwd, "AGENTS.md"), "nested guidance")
	writeModeTestFile(t, filepath.Join(cwd, "descendant", "AGENTS.md"), "descendant guidance")

	prompt, err := discoverInstructions(cwd, home)
	if err != nil {
		t.Fatal(err)
	}
	h, r, n := strings.Index(prompt, "home guidance"), strings.Index(prompt, "root guidance"), strings.Index(prompt, "nested guidance")
	if h < 0 || h >= r || r >= n || !strings.Contains(prompt, "nested/AGENTS.md") || strings.Contains(prompt, "outside guidance") || strings.Contains(prompt, "descendant guidance") {
		t.Fatalf("unexpected instruction snapshot: %q", prompt)
	}
}

func TestDiscoverInstructionsOutsideGit(t *testing.T) {
	base, home := t.TempDir(), t.TempDir()
	cwd := filepath.Join(base, "nested")
	writeModeTestFile(t, filepath.Join(base, "AGENTS.md"), "ignore this parent")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	if prompt, err := discoverInstructions(cwd, home); err != nil || prompt != "" {
		t.Fatalf("expected empty snapshot, got %q, %v", prompt, err)
	}
	path := filepath.Join(cwd, "AGENTS.md")
	if err := os.Symlink(filepath.Join(base, "AGENTS.md"), path); err != nil {
		t.Fatal(err)
	}
	if _, err := discoverInstructions(cwd, home); err == nil {
		t.Fatal("expected symlink to be rejected")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	writeModeTestFile(t, path, strings.Repeat("a", maxInstructions+1))
	if _, err := discoverInstructions(cwd, home); err == nil {
		t.Fatal("expected oversized file to be rejected")
	}
}

type modeTestEngine struct {
	engine.Engine
	prepared, subscribed []engine.Config
}

func (e *modeTestEngine) Prepare(_ context.Context, _ string, config engine.Config) error {
	e.prepared = append(e.prepared, config)
	return nil
}

func (e *modeTestEngine) Subscribe(_ context.Context, _ string, config engine.Config) (*engine.Subscription, error) {
	e.subscribed = append(e.subscribed, config)
	return &engine.Subscription{Cancel: func() {}}, nil
}

func TestModeLoadsInstructionsOnlyAtStart(t *testing.T) {
	ctx := context.Background()
	cwd := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	skillFile := filepath.Join(home, ".agents", "skills", "notes", "SKILL.md")
	writeModeTestFile(t, skillFile, "---\nname: notes\ndescription: startup skill\n---\n")
	instructionFile := filepath.Join(cwd, "AGENTS.md")
	writeModeTestFile(t, instructionFile, strings.Repeat("a", maxInstructions+1))
	store, err := Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	config := engine.Config{CWD: cwd, Mode: "mini", Model: "test-model", Tools: []string{"read"}, ThinkingLevel: "low"}
	session, err := store.Create(ctx, "test", cwd, config)
	if err != nil {
		t.Fatal(err)
	}
	e := &modeTestEngine{}
	h := &Chat{store: store, engine: e, preparing: make(map[string]bool)}
	run := func(id, kind, text, wantError string) Session {
		t.Helper()
		var reply any
		h.processCommand(ctx, session.UID, chatCommand{Type: kind, RequestID: id, Content: text}, func(frame any) { reply = frame })
		if wantError == "" {
			if _, ok := reply.(ackFrame); !ok {
				t.Fatalf("%q returned %+v", text, reply)
			}
		} else if frame, ok := reply.(errorFrame); !ok || frame.Code != wantError {
			t.Fatalf("%q returned %+v, want %s", text, reply, wantError)
		}
		saved, err := store.Get(ctx, session.UID)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	normal := run("1", "submit", "/mode\tnormal", "")
	if normal.Config.Mode != "normal" || normal.Config.SystemPrompt != "" || len(normal.Config.Skills) != 0 || normal.Lifecycle != "created" || len(e.prepared) != 0 {
		t.Fatalf("mode selection should not load instructions or prepare the worker: %+v", normal)
	}
	invalid := run("2", "submit", "/mode other", "configuration")
	if invalid.Config.Mode != "normal" {
		t.Fatalf("invalid command changed mode: %+v", invalid.Config)
	}
	failed := run("3", "start", "/start", "configuration")
	if failed.Lifecycle != "created" || failed.Config.SystemPrompt != "" || len(e.prepared) != 0 {
		t.Fatalf("failed discovery changed the preview: %+v", failed)
	}
	writeModeTestFile(t, instructionFile, "startup snapshot")
	started := run("4", "start", "/start", "")
	prompt := started.Config.SystemPrompt
	if started.Lifecycle != "started" || !strings.Contains(prompt, "startup snapshot") || started.Config.Model != config.Model || started.Config.ThinkingLevel != config.ThinkingLevel || len(started.Config.Tools) != 1 || started.Config.Tools[0] != "read" {
		t.Fatalf("unexpected startup config: %+v", started.Config)
	}
	if len(e.prepared) != 1 || len(e.subscribed) != 1 || e.prepared[0].SystemPrompt != prompt || e.subscribed[0].SystemPrompt != prompt {
		t.Fatalf("worker did not receive saved startup config: %+v", e)
	}
	if !slices.Equal(started.Config.Skills, []string{"notes"}) || !slices.Equal(e.subscribed[0].Skills, started.Config.Skills) || !strings.Contains(prompt, "startup skill") {
		t.Fatalf("skill catalog was not saved and passed to the worker: %+v", started.Config)
	}
	writeModeTestFile(t, instructionFile, "edited after start")
	writeModeTestFile(t, skillFile, "---\nname: edited\ndescription: changed after start\n---\n")
	replay := run("4", "start", "/start", "")
	if replay.Config.SystemPrompt != prompt || !slices.Equal(replay.Config.Skills, started.Config.Skills) || len(e.subscribed) != 1 {
		t.Fatalf("repeated start changed the saved snapshot: %+v", replay)
	}
	// The original mode command can be replayed, but a new one is rejected.
	run("1", "submit", "/mode normal", "")
	frozen := run("5", "submit", "/mode mini", "config_frozen")
	if frozen.Config.Mode != "normal" || frozen.Config.SystemPrompt != prompt || len(frozen.Notices) != 1 {
		t.Fatalf("started session changed modes: %+v", frozen)
	}

	session, err = store.Create(ctx, "mini test", cwd, config)
	if err != nil {
		t.Fatal(err)
	}
	run("1", "submit", "/mode normal", "")
	run("2", "submit", "/mode mini", "")
	writeModeTestFile(t, instructionFile, strings.Repeat("a", maxInstructions+1))
	mini := run("3", "start", "/start", "")
	if mini.Config.Mode != "mini" || mini.Config.SystemPrompt != "" || len(mini.Config.Skills) != 0 || len(e.subscribed) != 2 || e.subscribed[1].SystemPrompt != "" {
		t.Fatalf("mini should not read instructions: %+v", mini.Config)
	}
}
