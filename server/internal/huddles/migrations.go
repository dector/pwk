package huddles

import (
	"context"
	"database/sql"
	"fmt"
)

// Versions 0–4 use the legacy table names. Version 5 renames them in place.
func migrate(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > 14 {
		return fmt.Errorf("unsupported schema version %d", version)
	}
	if version == 0 {
		if _, err := tx.ExecContext(ctx, `
			CREATE TABLE IF NOT EXISTS sessions (
				uid TEXT PRIMARY KEY NOT NULL,
				title TEXT NOT NULL,
				cwd TEXT NOT NULL,
				created_at TEXT NOT NULL,
				updated_at TEXT NOT NULL
			);
			ALTER TABLE sessions ADD COLUMN deleted_at TEXT;
		`); err != nil {
			return err
		}
	}
	if version < 2 {
		if _, err := tx.ExecContext(ctx, `
			ALTER TABLE sessions ADD COLUMN lifecycle TEXT NOT NULL DEFAULT 'started';
			ALTER TABLE sessions ADD COLUMN config TEXT;
		`); err != nil {
			return err
		}
	}
	if version < 3 {
		if _, err := tx.ExecContext(ctx, `
			CREATE TABLE session_notices (
				session_uid TEXT NOT NULL,
				id TEXT NOT NULL,
				content TEXT NOT NULL,
				created_at TEXT NOT NULL,
				PRIMARY KEY (session_uid, id)
			);
		`); err != nil {
			return err
		}
	}
	if version < 4 {
		if _, err := tx.ExecContext(ctx, `
			ALTER TABLE sessions ADD COLUMN archived INTEGER NOT NULL DEFAULT 0;
		`); err != nil {
			return err
		}
	}
	if version < 5 {
		if _, err := tx.ExecContext(ctx, `
			ALTER TABLE sessions RENAME TO huddles;
			ALTER TABLE session_notices RENAME TO huddle_notices;
			ALTER TABLE huddle_notices RENAME COLUMN session_uid TO huddle_uid;
			PRAGMA user_version = 5;
		`); err != nil {
			return err
		}
	}
	if version < 6 {
		if _, err := tx.ExecContext(ctx, `
			ALTER TABLE huddles ADD COLUMN completed INTEGER NOT NULL DEFAULT 0;
			PRAGMA user_version = 6;
		`); err != nil {
			return err
		}
	}
	if version < 7 {
		if _, err := tx.ExecContext(ctx, `
			ALTER TABLE huddles ADD COLUMN finished_reply_id INTEGER NOT NULL DEFAULT 0;
			ALTER TABLE huddles ADD COLUMN seen_reply_id INTEGER NOT NULL DEFAULT 0;
			PRAGMA user_version = 7;
		`); err != nil {
			return err
		}
	}
	if version < 8 {
		if _, err := tx.ExecContext(ctx, `
			ALTER TABLE huddles ADD COLUMN draft_text TEXT NOT NULL DEFAULT '';
			ALTER TABLE huddles ADD COLUMN draft_revision INTEGER NOT NULL DEFAULT 0;
			PRAGMA user_version = 8;
		`); err != nil {
			return err
		}
	}
	if version < 9 {
		if _, err := tx.ExecContext(ctx, `
			ALTER TABLE huddles ADD COLUMN headless INTEGER NOT NULL DEFAULT 0;
			PRAGMA user_version = 9;
		`); err != nil {
			return err
		}
	}
	if version < 10 {
		if _, err := tx.ExecContext(ctx, `
			ALTER TABLE huddles ADD COLUMN parent_uid TEXT REFERENCES huddles(uid);
			CREATE INDEX huddles_parent_uid ON huddles(parent_uid) WHERE deleted_at IS NULL;
			PRAGMA user_version = 10;
		`); err != nil {
			return err
		}
	}
	if version < 11 {
		if _, err := tx.ExecContext(ctx, `
			ALTER TABLE huddles ADD COLUMN share_token TEXT;
			CREATE UNIQUE INDEX huddles_share_token ON huddles(share_token) WHERE share_token IS NOT NULL;
			PRAGMA user_version = 11;
		`); err != nil {
			return err
		}
	}
	if version < 12 {
		if _, err := tx.ExecContext(ctx, `
			CREATE TABLE huddle_chain_members (
				huddle_uid TEXT PRIMARY KEY NOT NULL REFERENCES huddles(uid),
				chain_id TEXT NOT NULL,
				position INTEGER NOT NULL,
				UNIQUE (chain_id, position)
			);
			PRAGMA user_version = 12;
		`); err != nil {
			return err
		}
	}
	if version < 13 {
		if _, err := tx.ExecContext(ctx, `
			ALTER TABLE huddles ADD COLUMN auto_title_state TEXT NOT NULL DEFAULT '';
			PRAGMA user_version = 13;
		`); err != nil {
			return err
		}
	}
	// The fork ledger has its own additive layout.
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS huddle_forks (
			source_uid TEXT NOT NULL,
			request_id TEXT NOT NULL,
			entry_id TEXT NOT NULL,
			role TEXT NOT NULL,
			destination_uid TEXT NOT NULL UNIQUE,
			title TEXT NOT NULL,
			config TEXT NOT NULL,
			completed INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (source_uid, request_id)
		)
	`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS huddle_workers (
			parent_uid TEXT NOT NULL REFERENCES huddles(uid),
			request_id TEXT NOT NULL,
			prompt TEXT NOT NULL,
			started_at INTEGER NOT NULL,
			child_uid TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'running',
			output TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (parent_uid, request_id)
		);
		UPDATE huddle_workers SET status = 'interrupted', output = 'The server restarted before the result was recorded. Check the sub-huddle.'
		WHERE status = 'running';
	`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS huddle_run_errors (
			huddle_uid TEXT NOT NULL REFERENCES huddles(uid),
			failure_id TEXT NOT NULL,
			observed_at INTEGER NOT NULL,
			message TEXT NOT NULL,
			UNIQUE (huddle_uid, failure_id)
		);
	`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS huddle_tool_sends (
			huddle_uid TEXT PRIMARY KEY NOT NULL REFERENCES huddles(uid),
			request_id TEXT NOT NULL,
			tools TEXT NOT NULL
		)
	`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS huddle_ufo_submissions (
			huddle_uid TEXT NOT NULL REFERENCES huddles(uid),
			request_id TEXT NOT NULL,
			input_digest TEXT NOT NULL,
			turn_uid TEXT NOT NULL,
			PRIMARY KEY (huddle_uid, request_id)
		)
	`); err != nil {
		return err
	}
	if version < 14 {
		// Rename the opt-in in saved configs and pending writes. Leave Durable's
		// historical tool calls untouched so an interrupted turn can replay.
		for _, field := range []struct{ table, column, path string }{
			{"huddles", "config", "'$.tools'"},
			{"huddle_forks", "config", "'$.tools'"},
			{"huddle_tool_sends", "tools", "CASE json_type(tools) WHEN 'array' THEN '$' ELSE '$.tools' END"},
		} {
			query := fmt.Sprintf(`UPDATE %[1]s SET %[2]s = json_set(%[2]s, %[3]s, json((
				SELECT json_group_array(CASE value WHEN 'codemode' THEN 'codemode_js' ELSE value END ORDER BY key)
				FROM json_each(%[2]s, %[3]s)
			))) WHERE EXISTS (SELECT 1 FROM json_each(%[2]s, %[3]s) WHERE value = 'codemode')`, field.table, field.column, field.path)
			if _, err := tx.ExecContext(ctx, query); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "PRAGMA user_version = 14"); err != nil {
			return err
		}
	}
	return tx.Commit()
}
