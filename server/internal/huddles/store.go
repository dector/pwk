package huddles

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/dector/pwk/server/pkg/pidur"

	gonanoid "github.com/matoous/go-nanoid/v2"
	"modernc.org/sqlite"
)

const (
	uidAlphabet = "23456789abcdefghjkmnpqrstuvwxyz"
	uidLength   = 10
	// Fixed-width fractional seconds preserve chronological TEXT ordering in SQLite.
	timestampLayout = "2006-01-02T15:04:05.000000000Z07:00"
)

// Huddle is a conversation tied to a server-side working directory.
type Huddle struct {
	UID            string        `json:"uid"`
	Title          string        `json:"title"`
	CWD            string        `json:"cwd"`
	Lifecycle      string        `json:"lifecycle"`
	Archived       bool          `json:"archived"`
	Completed      bool          `json:"completed"`
	ParentUID      string        `json:"parent_uid,omitempty"`
	ChildCount     int           `json:"child_count"`
	Headless       bool          `json:"headless"`
	NeedsAttention bool          `json:"needs_attention"`
	Config         *pidur.Config `json:"config"`
	ProjectWarning string        `json:"project_warning,omitempty"` // Recomputed on open, not stored.
	Notices        []Notice      `json:"notices"`
	CreatedAt      time.Time     `json:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
}

var errHuddleHasChildren = errors.New("cannot delete a huddle with sub-huddles")

type Store struct {
	db    *sql.DB
	locks sync.Map
}

// lockHuddle serializes engine operations and configuration changes across viewers.
func (s *Store) lockHuddle(ctx context.Context, uid string) (func(), error) {
	value, _ := s.locks.LoadOrStore(uid, make(chan struct{}, 1))
	lock := value.(chan struct{})
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// tryLockHuddle admits commands without retaining stale mutations behind an operation.
func (s *Store) tryLockHuddle(uid string) (func(), error) {
	value, _ := s.locks.LoadOrStore(uid, make(chan struct{}, 1))
	lock := value.(chan struct{})
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	default:
		return nil, &pidur.Error{Code: "busy", Message: "huddle is busy"}
	}
}

func Open(ctx context.Context, path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// Keep connection-local pragmas effective for every query.
	db.SetMaxOpenConns(1)
	_, err = db.ExecContext(ctx, `
		PRAGMA busy_timeout = 5000;
		PRAGMA journal_mode = WAL;
	`)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize huddle database: %w", err)
	}
	if err := migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate huddle database: %w", err)
	}
	return &Store{db: db}, nil
}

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
	if version > 10 {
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
	return tx.Commit()
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Create(ctx context.Context, title, cwd string, config pidur.Config) (Huddle, error) {
	return s.create(ctx, title, cwd, config, false, "")
}

func (s *Store) create(ctx context.Context, title, cwd string, config pidur.Config, headless bool, parentUID string) (Huddle, error) {
	configJSON, err := json.Marshal(config)
	if err != nil {
		return Huddle{}, fmt.Errorf("encode huddle config: %w", err)
	}
	now := time.Now().UTC()
	huddle := Huddle{Title: title, CWD: cwd, Lifecycle: "created", Headless: headless, ParentUID: parentUID, Config: &config, Notices: []Notice{}, CreatedAt: now, UpdatedAt: now}
	for range 10 {
		uid, err := gonanoid.Generate(uidAlphabet, uidLength)
		if err != nil {
			return Huddle{}, fmt.Errorf("generate huddle UID: %w", err)
		}
		err = s.db.QueryRowContext(ctx, `
			INSERT INTO huddles (uid, title, cwd, lifecycle, config, created_at, updated_at, headless, parent_uid)
			SELECT ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, '')
			WHERE ? = '' OR EXISTS (SELECT 1 FROM huddles WHERE uid = ? AND deleted_at IS NULL)
			RETURNING uid`,
			uid, title, cwd, huddle.Lifecycle, string(configJSON), now.Format(timestampLayout), now.Format(timestampLayout), headless,
			parentUID, parentUID, parentUID).Scan(&huddle.UID)
		if err == nil {
			return huddle, nil
		}
		var sqliteErr *sqlite.Error
		// SQLITE_CONSTRAINT_PRIMARYKEY: retry only UID collisions.
		if !errors.As(err, &sqliteErr) || sqliteErr.Code() != 1555 {
			return Huddle{}, err
		}
	}
	return Huddle{}, errors.New("could not generate a unique huddle UID after 10 attempts")
}

const huddleColumns = `uid, title, cwd, lifecycle, config, created_at, updated_at, archived, completed, headless,
	finished_reply_id > seen_reply_id, parent_uid,
	(SELECT count(*) FROM huddles AS child WHERE child.parent_uid = huddles.uid AND child.deleted_at IS NULL)`

func (s *Store) Get(ctx context.Context, uid string) (Huddle, error) {
	huddle, err := scanHuddle(s.db.QueryRowContext(ctx,
		`SELECT `+huddleColumns+` FROM huddles WHERE uid = ? AND deleted_at IS NULL`, uid))
	if err != nil {
		return Huddle{}, err
	}
	huddle.Notices, err = s.Notices(ctx, uid)
	return huddle, err
}

// ProjectRecoveryConfig serves only huddles the worker found to have admitted
// work. Include soft-deleted rows: deletion does not interrupt an admitted run.
func (s *Store) ProjectRecoveryConfig(ctx context.Context, projectUUID, uid string) (pidur.Config, error) {
	var data string
	var config pidur.Config
	err := s.db.QueryRowContext(ctx, `SELECT config FROM huddles WHERE uid = ? AND lifecycle = 'started' AND config IS NOT NULL`, uid).Scan(&data)
	if err != nil {
		return config, err
	}
	if err := json.Unmarshal([]byte(data), &config); err != nil {
		return config, err
	}
	if config.ProjectUUID != projectUUID {
		return pidur.Config{}, errors.New("recovery config belongs to a different project")
	}
	return config, nil
}

// List excludes archived huddles unless explicitly requested. A nil filter lists all.
func (s *Store) List(ctx context.Context, archived *bool, completedOnly bool) ([]Huddle, error) {
	return s.list(ctx, archived, completedOnly, "", false)
}

func (s *Store) list(ctx context.Context, archived *bool, completedOnly bool, parentUID string, topLevel bool) ([]Huddle, error) {
	query := `SELECT ` + huddleColumns + ` FROM huddles WHERE deleted_at IS NULL`
	var args []any
	if topLevel {
		query += ` AND parent_uid IS NULL`
	} else if parentUID != "" {
		query += ` AND parent_uid = ?`
		args = append(args, parentUID)
	}
	if archived != nil {
		query += ` AND archived = ?`
		args = append(args, *archived)
	}
	if completedOnly {
		query += ` AND completed = 1`
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY completed, created_at DESC, uid`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	huddles := make([]Huddle, 0)
	for rows.Next() {
		huddle, err := scanHuddle(rows)
		if err != nil {
			return nil, err
		}
		huddles = append(huddles, huddle)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range huddles {
		huddles[i].Notices, err = s.Notices(ctx, huddles[i].UID)
		if err != nil {
			return nil, err
		}
	}
	return huddles, nil
}

func (s *Store) Rename(ctx context.Context, uid, title string) (Huddle, error) {
	now := time.Now().UTC().Format(timestampLayout)
	huddle, err := scanHuddle(s.db.QueryRowContext(ctx, `
		UPDATE huddles SET title = ?, updated_at = ?
		WHERE uid = ? AND deleted_at IS NULL
		RETURNING `+huddleColumns, title, now, uid))
	if err != nil {
		return Huddle{}, err
	}
	huddle.Notices, err = s.Notices(ctx, uid)
	return huddle, err
}

// AddTools atomically updates only created huddles, including when Start races it.
func (s *Store) AddTools(ctx context.Context, uid string, tools ...string) (Huddle, error) {
	for _, tool := range tools {
		switch tool {
		case "read", "bash", "edit", "write", "worker":
		default:
			return Huddle{}, &pidur.Error{Code: "invalid_command", Message: "unsupported tool; available: read, bash, edit, write, worker"}
		}
	}
	encoded, err := json.Marshal(tools)
	if err != nil {
		return Huddle{}, err
	}
	now := time.Now().UTC().Format(timestampLayout)
	huddle, err := scanHuddle(s.db.QueryRowContext(ctx, `
		UPDATE huddles SET
			config = json_set(config, '$.tools', json((
				SELECT json_group_array(value) FROM (
					SELECT DISTINCT value FROM (
						SELECT value FROM json_each(config, '$.tools')
						UNION ALL SELECT value FROM json_each(?1)
					)
				)
			))),
			updated_at = CASE WHEN EXISTS (
				SELECT 1 FROM json_each(?1) AS requested
				WHERE NOT EXISTS (SELECT 1 FROM json_each(config, '$.tools') WHERE value = requested.value)
			) THEN ?2 ELSE updated_at END
		WHERE uid = ?3 AND deleted_at IS NULL AND lifecycle = 'created' AND config IS NOT NULL
		RETURNING `+huddleColumns, string(encoded), now, uid))
	if errors.Is(err, sql.ErrNoRows) {
		if _, lookupErr := s.Get(ctx, uid); lookupErr != nil {
			return Huddle{}, lookupErr
		}
		return Huddle{}, &pidur.Error{Code: "config_frozen", Message: "tools can only be added while the huddle is created"}
	}
	return huddle, err
}

// Start saves the resolved configuration together with the lifecycle transition.
func (s *Store) Start(ctx context.Context, uid string, config pidur.Config) (Huddle, error) {
	configJSON, err := json.Marshal(config)
	if err != nil {
		return Huddle{}, err
	}
	now := time.Now().UTC().Format(timestampLayout)
	return scanHuddle(s.db.QueryRowContext(ctx, `
		UPDATE huddles SET
			updated_at = CASE WHEN lifecycle = 'started' THEN updated_at ELSE ? END,
			config = CASE WHEN lifecycle = 'started' THEN config ELSE ? END,
			lifecycle = 'started'
		WHERE uid = ? AND deleted_at IS NULL AND config IS NOT NULL
		RETURNING `+huddleColumns, now, string(configJSON), uid))
}

// EnsureConfig freezes a legacy huddle's preview without overwriting an existing snapshot.
func (s *Store) EnsureConfig(ctx context.Context, uid string, config pidur.Config) (Huddle, error) {
	configJSON, err := json.Marshal(config)
	if err != nil {
		return Huddle{}, fmt.Errorf("encode huddle config: %w", err)
	}
	return scanHuddle(s.db.QueryRowContext(ctx, `
		UPDATE huddles SET config = COALESCE(config, ?)
		WHERE uid = ? AND deleted_at IS NULL
		RETURNING `+huddleColumns, string(configJSON), uid))
}

// SetArchived changes visibility without changing lifecycle or conversation history.
func (s *Store) SetArchived(ctx context.Context, uid string, archived bool) (Huddle, error) {
	now := time.Now().UTC().Format(timestampLayout)
	huddle, err := scanHuddle(s.db.QueryRowContext(ctx, `
		UPDATE huddles SET
			updated_at = CASE WHEN archived = ? THEN updated_at ELSE ? END,
			archived = ?
		WHERE uid = ? AND deleted_at IS NULL
		RETURNING `+huddleColumns, archived, now, archived, uid))
	if err != nil {
		return Huddle{}, err
	}
	huddle.Notices, err = s.Notices(ctx, uid)
	return huddle, err
}

// RecordFinishedReply and MarkReplySeen advance independently. A stale snapshot
// or acknowledgment must never overwrite a newer reply or seen position.
func (s *Store) RecordFinishedReply(ctx context.Context, uid string, id uint64) (bool, error) {
	return s.updateAttention(ctx, `
		UPDATE huddles SET finished_reply_id = ?1
		WHERE uid = ?2 AND deleted_at IS NULL AND finished_reply_id < ?1`, uid, id)
}

func (s *Store) MarkReplySeen(ctx context.Context, uid string, id uint64) (bool, error) {
	return s.updateAttention(ctx, `
		UPDATE huddles SET seen_reply_id = ?1
		WHERE uid = ?2 AND deleted_at IS NULL AND seen_reply_id < ?1 AND finished_reply_id >= ?1`, uid, id)
}

func (s *Store) updateAttention(ctx context.Context, query, uid string, id uint64) (bool, error) {
	result, err := s.db.ExecContext(ctx, query, id, uid)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count > 0, err
}

func (s *Store) attentionHuddles(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT uid FROM huddles WHERE deleted_at IS NULL AND finished_reply_id > seen_reply_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) childCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT parent_uid, count(*) FROM huddles
		WHERE deleted_at IS NULL AND parent_uid IS NOT NULL GROUP BY parent_uid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := make(map[string]int)
	for rows.Next() {
		var uid string
		var count int
		if err := rows.Scan(&uid, &count); err != nil {
			return nil, err
		}
		counts[uid] = count
	}
	return counts, rows.Err()
}

func (s *Store) queueProjects(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT uid, json_extract(config, '$.project_uuid') FROM huddles
		WHERE deleted_at IS NULL AND lifecycle = 'started' AND json_extract(config, '$.project_uuid') <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	projects := make(map[string][]string)
	for rows.Next() {
		var uid, project string
		if err := rows.Scan(&uid, &project); err != nil {
			return nil, err
		}
		projects[project] = append(projects[project], uid)
	}
	return projects, rows.Err()
}

func (s *Store) Complete(ctx context.Context, uid string) error {
	var completed bool
	return s.db.QueryRowContext(ctx, `
		UPDATE huddles SET
			updated_at = CASE WHEN completed THEN updated_at ELSE ? END,
			completed = 1
		WHERE uid = ? AND deleted_at IS NULL
		RETURNING completed`, time.Now().UTC().Format(timestampLayout), uid).Scan(&completed)
}

// Reactivate clears both history flags after the engine accepts a message.
func (s *Store) Reactivate(ctx context.Context, uid string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE huddles SET completed = 0, archived = 0, updated_at = ?
		WHERE uid = ? AND deleted_at IS NULL AND (completed OR archived)`, time.Now().UTC().Format(timestampLayout), uid)
	return err
}

func (s *Store) Delete(ctx context.Context, uid string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(timestampLayout)
	var deletedUID string
	err = tx.QueryRowContext(ctx, `
		UPDATE huddles SET deleted_at = ?, updated_at = ?
		WHERE uid = ? AND deleted_at IS NULL AND NOT EXISTS (
			SELECT 1 FROM huddles AS child WHERE child.parent_uid = huddles.uid AND child.deleted_at IS NULL
		)
		RETURNING uid`, now, now, uid).Scan(&deletedUID)
	if errors.Is(err, sql.ErrNoRows) {
		if err := tx.QueryRowContext(ctx, `SELECT uid FROM huddles WHERE uid = ? AND deleted_at IS NULL`, uid).Scan(&deletedUID); err != nil {
			return err
		}
		return errHuddleHasChildren
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func scanHuddle(row interface{ Scan(...any) error }) (Huddle, error) {
	huddle := Huddle{Notices: []Notice{}}
	var createdAt, updatedAt string
	var configJSON, parentUID sql.NullString
	if err := row.Scan(&huddle.UID, &huddle.Title, &huddle.CWD, &huddle.Lifecycle, &configJSON, &createdAt, &updatedAt, &huddle.Archived, &huddle.Completed, &huddle.Headless, &huddle.NeedsAttention, &parentUID, &huddle.ChildCount); err != nil {
		return Huddle{}, err
	}
	huddle.ParentUID = parentUID.String
	if configJSON.Valid {
		huddle.Config = new(pidur.Config)
		if err := json.Unmarshal([]byte(configJSON.String), huddle.Config); err != nil {
			return Huddle{}, fmt.Errorf("decode huddle config: %w", err)
		}
	}
	var err error
	huddle.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return Huddle{}, err
	}
	huddle.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt)
	return huddle, err
}
