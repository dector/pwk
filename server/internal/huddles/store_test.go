package huddles

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

func TestMigrateHuddleStore(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "pwk.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `
		CREATE TABLE sessions (
			uid TEXT PRIMARY KEY NOT NULL, title TEXT NOT NULL, cwd TEXT NOT NULL,
			created_at TEXT NOT NULL, updated_at TEXT NOT NULL, deleted_at TEXT,
			lifecycle TEXT NOT NULL DEFAULT 'started', config TEXT, archived INTEGER NOT NULL DEFAULT 0
		);
		CREATE TABLE session_notices (
			session_uid TEXT NOT NULL, id TEXT NOT NULL, content TEXT NOT NULL,
			created_at TEXT NOT NULL, PRIMARY KEY (session_uid, id)
		);
		INSERT INTO sessions VALUES
			('saved', 'Saved', '/work', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', NULL, 'started', '{"model":"test","tools":["read","codemode","bash"]}', 1),
			('deleted', 'Deleted', '/work', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', 'started', NULL, 0);
		INSERT INTO session_notices VALUES ('saved', 'notice', 'Kept', '2026-01-01T00:00:00Z');
		PRAGMA user_version = 4;
	`)
	closeErr := db.Close()
	if err != nil || closeErr != nil {
		t.Fatal(errors.Join(err, closeErr))
	}

	// The first open upgrades the database; the second must leave it intact.
	for _, name := range []string{"upgrade", "reopen"} {
		t.Run(name, func(t *testing.T) {
			store, err := Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			huddle, err := store.Get(ctx, "saved")
			if err != nil || huddle.UID != "saved" || huddle.Title != "Saved" || huddle.Lifecycle != "started" || !huddle.Archived ||
				huddle.Config == nil || huddle.Config.Model != "test" || !slices.Equal(huddle.Config.Tools, []string{"read", "codemode_js", "bash"}) ||
				len(huddle.Notices) != 1 || huddle.Notices[0].Content != "Kept" {
				t.Fatalf("existing huddle was not preserved: %+v, %v", huddle, err)
			}
			if _, err := store.Get(ctx, "deleted"); !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("deleted huddle should stay hidden, got %v", err)
			}
			var version, legacyTables int
			if err := store.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != 14 {
				t.Fatalf("expected schema version 14, got %d: %v", version, err)
			}
			if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE name IN ('sessions', 'session_notices')`).Scan(&legacyTables); err != nil || legacyTables != 0 {
				t.Fatalf("expected no legacy tables, got %d: %v", legacyTables, err)
			}
		})
	}
}

func TestMigrateCodemodePendingWrites(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "pwk.db")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.db.ExecContext(ctx, `
		PRAGMA user_version = 13;
		INSERT INTO huddle_forks (source_uid, request_id, entry_id, role, destination_uid, title, config)
		VALUES ('source', 'request', '', 'user', 'fork', 'Fork', '{"tools":["codemode","read"]}');
		INSERT INTO huddle_tool_sends VALUES
			('legacy', 'req1', '["read","codemode"]'),
			('current', 'req2', '{"tools":["codemode","write"],"system_prompt":"codemode"}');
	`)
	if err := errors.Join(err, store.Close()); err != nil {
		t.Fatal(err)
	}
	store, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for query, want := range map[string]string{
		`SELECT config FROM huddle_forks`:                                  `{"tools":["codemode_js","read"]}`,
		`SELECT tools FROM huddle_tool_sends WHERE huddle_uid = 'legacy'`:  `["read","codemode_js"]`,
		`SELECT tools FROM huddle_tool_sends WHERE huddle_uid = 'current'`: `{"tools":["codemode_js","write"],"system_prompt":"codemode"}`,
	} {
		var got string
		if err := store.db.QueryRowContext(ctx, query).Scan(&got); err != nil || got != want {
			t.Errorf("%s: got %q, want %q (%v)", query, got, want, err)
		}
	}
}

func TestCodemodeJSOptInBeforeStart(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "pwk.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cwd := t.TempDir()
	cfg := durable.Config{CWD: cwd, Mode: "mini", Model: "test-model", Tools: []string{"read"}}
	huddle, err := store.Create(ctx, "Codemode opt-in", cwd, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(huddle.Config.Tools, []string{"read"}) {
		t.Fatalf("Codemode must not be added by default: %+v", huddle.Config.Tools)
	}
	chat := &Chat{store: store}
	add := func() any {
		var reply any
		chat.processCommand(ctx, huddle.UID, chatCommand{Type: "add_tool", RequestID: "codemode-opt-in", Tool: "codemode_js"}, func(frame any) { reply = frame })
		return reply
	}
	if reply := add(); reply != (ackFrame{Type: "ack", RequestID: "codemode-opt-in"}) {
		t.Fatalf("could not opt in to Codemode: %+v", reply)
	}
	saved, err := store.Get(ctx, huddle.UID)
	if err != nil || saved.Lifecycle != "created" || !slices.Equal(saved.Config.Tools, []string{"read", "codemode_js"}) {
		t.Fatalf("unexpected opt-in config: %+v, %v", saved, err)
	}
	if _, err := store.Start(ctx, huddle.UID, *saved.Config); err != nil {
		t.Fatal(err)
	}
	reply := add()
	if frame, ok := reply.(errorFrame); !ok || frame.Code != "config_frozen" {
		t.Fatalf("tool selection should be frozen after start: %+v", reply)
	}
}
