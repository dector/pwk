package sessions

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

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
	UID       string    `json:"uid"`
	Title     string    `json:"title"`
	CWD       string    `json:"cwd"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Store struct {
	db *sql.DB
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
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Create(ctx context.Context, title, cwd string) (Session, error) {
	now := time.Now().UTC()
	session := Session{Title: title, CWD: cwd, CreatedAt: now, UpdatedAt: now}
	for range 10 {
		uid, err := gonanoid.Generate(uidAlphabet, uidLength)
		if err != nil {
			return Session{}, fmt.Errorf("generate session UID: %w", err)
		}
		session.UID = uid
		_, err = s.db.ExecContext(ctx,
			`INSERT INTO sessions (uid, title, cwd, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
			uid, title, cwd, now.Format(timestampLayout), now.Format(timestampLayout))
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
	return scanSession(s.db.QueryRowContext(ctx,
		`SELECT uid, title, cwd, created_at, updated_at FROM sessions WHERE uid = ?`, uid))
}

func (s *Store) List(ctx context.Context) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT uid, title, cwd, created_at, updated_at FROM sessions ORDER BY created_at DESC, uid`)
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
	return sessions, rows.Err()
}

func scanSession(row interface{ Scan(...any) error }) (Session, error) {
	var session Session
	var createdAt, updatedAt string
	if err := row.Scan(&session.UID, &session.Title, &session.CWD, &createdAt, &updatedAt); err != nil {
		return Session{}, err
	}
	var err error
	session.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return Session{}, err
	}
	session.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt)
	return session, err
}
