package main

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"
	_ "modernc.org/sqlite"
)

type vocabularyResult struct {
	dialog *vocabularyDialog
	states map[vocabularyPair]bool
	err    error
}

func (d *vocabularyDialog) run(toggle *vocabularyPair) tea.Cmd {
	d.busy, d.err = true, nil
	pairs := d.pairs
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		states, err := updateVocabularyStore(ctx, pairs, toggle)
		return vocabularyResult{dialog: d, states: states, err: err}
	}
}

func (r vocabularyResult) apply() {
	d := r.dialog
	d.busy, d.err = false, r.err
	if r.err != nil {
		return
	}
	if d.saved == nil {
		d.saved = r.states
		return
	}
	for pair, saved := range r.states {
		d.saved[pair] = saved
	}
}

func openVocabularyStore(ctx context.Context) (*sql.DB, error) {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(dataHome) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		dataHome = filepath.Join(home, ".local", "share")
	}
	dir := filepath.Join(dataHome, "pwk")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "vocabulary.sqlite")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=rw&_pragma=busy_timeout(2000)&_txlock=immediate"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	if err := migrateVocabularyStore(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrateVocabularyStore(ctx context.Context, db *sql.DB) error {
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil || version >= 1 {
		return err
	}
	// Recheck under the write lock in case another TUI instance has migrated it.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil || version >= 1 {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS vocabulary (
			word TEXT NOT NULL,
			meaning TEXT NOT NULL,
			PRIMARY KEY (word, meaning)
		);
		CREATE TABLE vocabulary_next (
			word TEXT NOT NULL,
			meaning TEXT NOT NULL,
			sentence TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (word, meaning, sentence)
		);
		INSERT INTO vocabulary_next (word, meaning) SELECT word, meaning FROM vocabulary;
		DROP TABLE vocabulary;
		ALTER TABLE vocabulary_next RENAME TO vocabulary;
		PRAGMA user_version = 1;
	`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func updateVocabularyStore(ctx context.Context, pairs []vocabularyPair, toggle *vocabularyPair) (map[vocabularyPair]bool, error) {
	db, err := openVocabularyStore(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if toggle != nil {
		saved, err := toggleVocabularyPair(ctx, db, *toggle)
		if err != nil {
			return nil, err
		}
		return map[vocabularyPair]bool{*toggle: saved}, nil
	}
	states := make(map[vocabularyPair]bool, len(pairs))
	for _, pair := range pairs {
		var saved bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM vocabulary WHERE word = ? AND meaning = ? AND sentence = ?)`,
			pair.word, pair.meaning, pair.sentence).Scan(&saved); err != nil {
			return nil, err
		}
		states[pair] = saved
	}
	return states, nil
}

func toggleVocabularyPair(ctx context.Context, db *sql.DB, pair vocabularyPair) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `DELETE FROM vocabulary WHERE word = ? AND meaning = ? AND sentence = ?`,
		pair.word, pair.meaning, pair.sentence)
	if err != nil {
		return false, err
	}
	removed, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if removed == 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO vocabulary (word, meaning, sentence) VALUES (?, ?, ?)`,
			pair.word, pair.meaning, pair.sentence); err != nil {
			return false, err
		}
	}
	return removed == 0, tx.Commit()
}
