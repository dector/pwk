package sessions

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"pwk/server/internal/engine"

	gonanoid "github.com/matoous/go-nanoid/v2"
	"modernc.org/sqlite"
)

const (
	uidAlphabet = "23456789abcdefghjkmnpqrstuvwxyz"
	uidLength   = 10
	// Fixed-width fractional seconds preserve chronological TEXT ordering in SQLite.
	timestampLayout = "2006-01-02T15:04:05.000000000Z07:00"
)

// Session is a conversation tied to a server-side working directory.
type Session struct {
	UID       string         `json:"uid"`
	Title     string         `json:"title"`
	CWD       string         `json:"cwd"`
	Lifecycle string         `json:"lifecycle"`
	Archived  bool           `json:"archived"`
	Config    *engine.Config `json:"config"`
	Notices   []Notice       `json:"notices"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

type Store struct {
	db    *sql.DB
	locks sync.Map
}

// lockSession serializes engine operations and configuration changes across viewers.
func (s *Store) lockSession(ctx context.Context, uid string) (func(), error) {
	value, _ := s.locks.LoadOrStore(uid, make(chan struct{}, 1))
	lock := value.(chan struct{})
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// tryLockSession admits commands without retaining stale mutations behind an operation.
func (s *Store) tryLockSession(uid string) (func(), error) {
	value, _ := s.locks.LoadOrStore(uid, make(chan struct{}, 1))
	lock := value.(chan struct{})
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	default:
		return nil, &engine.Error{Code: "busy", Message: "session is busy"}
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
		CREATE TABLE IF NOT EXISTS sessions (
			uid TEXT PRIMARY KEY NOT NULL,
			title TEXT NOT NULL,
			cwd TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
	`)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize session database: %w", err)
	}
	if err := migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate session database: %w", err)
	}
	return &Store{db: db}, nil
}

// Version zero is the original sessions schema without soft-delete support.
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
	if version > 4 {
		return fmt.Errorf("unsupported schema version %d", version)
	}
	if version == 0 {
		if _, err := tx.ExecContext(ctx, `
			ALTER TABLE sessions ADD COLUMN deleted_at TEXT;
			PRAGMA user_version = 1;
		`); err != nil {
			return err
		}
	}
	if version < 2 {
		if _, err := tx.ExecContext(ctx, `
			ALTER TABLE sessions ADD COLUMN lifecycle TEXT NOT NULL DEFAULT 'started';
			ALTER TABLE sessions ADD COLUMN config TEXT;
			PRAGMA user_version = 2;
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
			PRAGMA user_version = 3;
		`); err != nil {
			return err
		}
	}
	if version < 4 {
		if _, err := tx.ExecContext(ctx, `
			ALTER TABLE sessions ADD COLUMN archived INTEGER NOT NULL DEFAULT 0;
			PRAGMA user_version = 4;
		`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Create(ctx context.Context, title, cwd string, config engine.Config) (Session, error) {
	configJSON, err := json.Marshal(config)
	if err != nil {
		return Session{}, fmt.Errorf("encode session config: %w", err)
	}
	now := time.Now().UTC()
	session := Session{Title: title, CWD: cwd, Lifecycle: "created", Config: &config, Notices: []Notice{}, CreatedAt: now, UpdatedAt: now}
	for range 10 {
		uid, err := gonanoid.Generate(uidAlphabet, uidLength)
		if err != nil {
			return Session{}, fmt.Errorf("generate session UID: %w", err)
		}
		session.UID = uid
		_, err = s.db.ExecContext(ctx,
			`INSERT INTO sessions (uid, title, cwd, lifecycle, config, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			uid, title, cwd, session.Lifecycle, string(configJSON), now.Format(timestampLayout), now.Format(timestampLayout))
		if err == nil {
			return session, nil
		}
		var sqliteErr *sqlite.Error
		// SQLITE_CONSTRAINT_PRIMARYKEY: retry only UID collisions.
		if !errors.As(err, &sqliteErr) || sqliteErr.Code() != 1555 {
			return Session{}, err
		}
	}
	return Session{}, errors.New("could not generate a unique session UID after 10 attempts")
}

func (s *Store) Get(ctx context.Context, uid string) (Session, error) {
	session, err := scanSession(s.db.QueryRowContext(ctx,
		`SELECT uid, title, cwd, lifecycle, config, created_at, updated_at, archived FROM sessions WHERE uid = ? AND deleted_at IS NULL`, uid))
	if err != nil {
		return Session{}, err
	}
	session.Notices, err = s.Notices(ctx, uid)
	return session, err
}

// List excludes archived sessions unless explicitly requested. A nil filter lists all.
func (s *Store) List(ctx context.Context, archived *bool) ([]Session, error) {
	query := `SELECT uid, title, cwd, lifecycle, config, created_at, updated_at, archived FROM sessions WHERE deleted_at IS NULL`
	var args []any
	if archived != nil {
		query += ` AND archived = ?`
		args = append(args, *archived)
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY created_at DESC, uid`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	sessions := make([]Session, 0)
	for rows.Next() {
		session, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range sessions {
		sessions[i].Notices, err = s.Notices(ctx, sessions[i].UID)
		if err != nil {
			return nil, err
		}
	}
	return sessions, nil
}

func (s *Store) Rename(ctx context.Context, uid, title string) (Session, error) {
	now := time.Now().UTC().Format(timestampLayout)
	session, err := scanSession(s.db.QueryRowContext(ctx, `
		UPDATE sessions SET title = ?, updated_at = ?
		WHERE uid = ? AND deleted_at IS NULL
		RETURNING uid, title, cwd, lifecycle, config, created_at, updated_at, archived`, title, now, uid))
	if err != nil {
		return Session{}, err
	}
	session.Notices, err = s.Notices(ctx, uid)
	return session, err
}

// AddTools atomically updates only created sessions, including when Start races it.
func (s *Store) AddTools(ctx context.Context, uid string, tools ...string) (Session, error) {
	for _, tool := range tools {
		switch tool {
		case "read", "bash", "edit", "write":
		default:
			return Session{}, &engine.Error{Code: "invalid_command", Message: "unsupported tool; available: read, bash, edit, write"}
		}
	}
	encoded, err := json.Marshal(tools)
	if err != nil {
		return Session{}, err
	}
	now := time.Now().UTC().Format(timestampLayout)
	session, err := scanSession(s.db.QueryRowContext(ctx, `
		UPDATE sessions SET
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
		RETURNING uid, title, cwd, lifecycle, config, created_at, updated_at, archived`, string(encoded), now, uid))
	if errors.Is(err, sql.ErrNoRows) {
		if _, lookupErr := s.Get(ctx, uid); lookupErr != nil {
			return Session{}, lookupErr
		}
		return Session{}, &engine.Error{Code: "config_frozen", Message: "tools can only be added while the session is created"}
	}
	return session, err
}

// Start saves the resolved configuration together with the lifecycle transition.
func (s *Store) Start(ctx context.Context, uid string, config engine.Config) (Session, error) {
	configJSON, err := json.Marshal(config)
	if err != nil {
		return Session{}, err
	}
	now := time.Now().UTC().Format(timestampLayout)
	return scanSession(s.db.QueryRowContext(ctx, `
		UPDATE sessions SET
			updated_at = CASE WHEN lifecycle = 'started' THEN updated_at ELSE ? END,
			config = CASE WHEN lifecycle = 'started' THEN config ELSE ? END,
			lifecycle = 'started'
		WHERE uid = ? AND deleted_at IS NULL AND config IS NOT NULL
		RETURNING uid, title, cwd, lifecycle, config, created_at, updated_at, archived`, now, string(configJSON), uid))
}

// EnsureConfig freezes a legacy session's preview without overwriting an existing snapshot.
func (s *Store) EnsureConfig(ctx context.Context, uid string, config engine.Config) (Session, error) {
	configJSON, err := json.Marshal(config)
	if err != nil {
		return Session{}, fmt.Errorf("encode session config: %w", err)
	}
	return scanSession(s.db.QueryRowContext(ctx, `
		UPDATE sessions SET config = COALESCE(config, ?)
		WHERE uid = ? AND deleted_at IS NULL
		RETURNING uid, title, cwd, lifecycle, config, created_at, updated_at, archived`, string(configJSON), uid))
}

// SetArchived changes visibility without changing lifecycle or conversation history.
func (s *Store) SetArchived(ctx context.Context, uid string, archived bool) (Session, error) {
	now := time.Now().UTC().Format(timestampLayout)
	session, err := scanSession(s.db.QueryRowContext(ctx, `
		UPDATE sessions SET
			updated_at = CASE WHEN archived = ? THEN updated_at ELSE ? END,
			archived = ?
		WHERE uid = ? AND deleted_at IS NULL
		RETURNING uid, title, cwd, lifecycle, config, created_at, updated_at, archived`, archived, now, archived, uid))
	if err != nil {
		return Session{}, err
	}
	session.Notices, err = s.Notices(ctx, uid)
	return session, err
}

func (s *Store) Delete(ctx context.Context, uid string) error {
	now := time.Now().UTC().Format(timestampLayout)
	result, err := s.db.ExecContext(ctx, `
		UPDATE sessions SET deleted_at = ?, updated_at = ?
		WHERE uid = ? AND deleted_at IS NULL`, now, now, uid)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func scanSession(row interface{ Scan(...any) error }) (Session, error) {
	session := Session{Notices: []Notice{}}
	var createdAt, updatedAt string
	var configJSON sql.NullString
	if err := row.Scan(&session.UID, &session.Title, &session.CWD, &session.Lifecycle, &configJSON, &createdAt, &updatedAt, &session.Archived); err != nil {
		return Session{}, err
	}
	if configJSON.Valid {
		session.Config = new(engine.Config)
		if err := json.Unmarshal([]byte(configJSON.String), session.Config); err != nil {
			return Session{}, fmt.Errorf("decode session config: %w", err)
		}
	}
	var err error
	session.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return Session{}, err
	}
	session.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt)
	return session, err
}
