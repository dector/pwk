package huddles

import (
	"context"
	"net/http"
	"path/filepath"
	"slices"
	"testing"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

type toolSettingsEngine struct {
	Engine
	tools []string
	busy  bool
}

func (e *toolSettingsEngine) Configure(_ context.Context, _ string, old, next durable.Config) error {
	if e.busy {
		return &durable.Error{Code: "busy", Message: "Huddle is busy"}
	}
	if !slices.Equal(e.tools, old.Tools) {
		return &durable.Error{Code: "configuration", Message: "Unexpected previous tools"}
	}
	e.tools = slices.Clone(next.Tools)
	return nil
}

func TestToolAliases(t *testing.T) {
	for _, lifecycle := range []string{"created", "started"} {
		t.Run(lifecycle, func(t *testing.T) {
			ctx := t.Context()
			store, err := Open(ctx, filepath.Join(t.TempDir(), "pwk.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			cwd := t.TempDir()
			cfg := durable.Config{CWD: cwd, Mode: "mini", Model: "test-model", Tools: []string{}}
			huddle, err := store.Create(ctx, "Tool aliases", cwd, cfg)
			if err != nil {
				t.Fatal(err)
			}
			var engine Engine // A created huddle must not configure the engine.
			live := &toolSettingsEngine{}
			if lifecycle == "started" {
				if _, err := store.Start(ctx, huddle.UID, cfg); err != nil {
					t.Fatal(err)
				}
				engine = live
			}
			chat := RegisterChat(http.NewServeMux(), store, engine)
			command := func(content string) any {
				var reply any
				chat.processCommand(ctx, huddle.UID, chatCommand{Type: "submit", RequestID: content, Content: content}, func(frame any) { reply = frame })
				return reply
			}
			checkTools := func(want []string) {
				t.Helper()
				saved, err := store.Get(ctx, huddle.UID)
				if err != nil || saved.Lifecycle != lifecycle || !slices.Equal(saved.Config.Tools, want) {
					t.Fatalf("expected %s huddle with tools %v, got %+v: %v", lifecycle, want, saved, err)
				}
				if engine != nil && !slices.Equal(live.tools, want) {
					t.Fatalf("engine tools = %v, want %v", live.tools, want)
				}
			}
			for _, tool := range configurableTools {
				for _, tc := range []struct {
					prefix string
					want   []string
				}{
					{"/t +", []string{tool}},
					{"/tool +", []string{tool}},
					{"/tool -", nil},
					{"/t -", nil},
				} {
					input := tc.prefix + tool
					if reply := command(input); reply != (ackFrame{Type: "ack", RequestID: input}) {
						t.Fatalf("%s: expected ack, got %+v", input, reply)
					}
					checkTools(tc.want)
				}
			}
			for _, input := range []string{"/t", "/tool read", "/t +read -bash", "/tool +handoff"} {
				if frame, ok := command(input).(errorFrame); !ok || frame.Code != "configuration" {
					t.Fatalf("%s: expected configuration error, got %+v", input, frame)
				}
			}
			if engine != nil {
				live.busy = true
				if frame, ok := command("/tool  +read").(errorFrame); !ok || frame.Code != "busy" {
					t.Fatalf("expected busy error, got %+v", frame)
				}
			}
			checkTools(nil)
		})
	}
}

func TestSetModelIDPreservesProviderPrefix(t *testing.T) {
	const id = "pwk/sol-6.2+auto"
	old := durable.Config{Model: "old", ThinkingLevel: "medium"}
	for option, want := range map[string]string{"model": "sol-6.2+auto", "model-id": id} {
		got, ghost, err := parseSettings("/set "+option+" "+id, old)
		if err != nil || ghost || got.Model != want || got.ThinkingLevel != old.ThinkingLevel {
			t.Fatalf("/set %s: got %+v, ghost=%v, err=%v", option, got, ghost, err)
		}
	}
}
