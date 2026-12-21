//go:build !js

package desktop

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	gonanoid "github.com/matoous/go-nanoid/v2"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	linkedServerUIDAlphabet = "23456789abcdefghjkmnpqrstuvwxyz"
	linkedServerUIDLength   = 5
)

var errServerAlreadyLinked = errors.New("server is already linked")

type linkedServer struct {
	uid, baseURL, alias string
}

type linkedServerStore struct{ *sql.DB }

func openLinkedServerStore() (*linkedServerStore, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("locate desktop config: %w", err)
	}
	dir := filepath.Join(configDir, "pwk")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create desktop config directory: %w", err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "pwk.db"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS linked_servers (
		uid TEXT PRIMARY KEY NOT NULL CHECK (length(uid) = 5 AND uid NOT GLOB '*[^` + linkedServerUIDAlphabet + `]*'),
		base_url TEXT NOT NULL UNIQUE,
		alias TEXT
	)`); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize linked servers: %w", err)
	}
	return &linkedServerStore{db}, nil
}

func (store *linkedServerStore) list() ([]linkedServer, error) {
	rows, err := store.Query(`SELECT uid, base_url, COALESCE(alias, '') FROM linked_servers ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var servers []linkedServer
	for rows.Next() {
		var server linkedServer
		if err := rows.Scan(&server.uid, &server.baseURL, &server.alias); err != nil {
			return nil, err
		}
		servers = append(servers, server)
	}
	return servers, rows.Err()
}

func (store *linkedServerStore) add(baseURL, alias string) (linkedServer, error) {
	for range 10 {
		uid, err := gonanoid.Generate(linkedServerUIDAlphabet, linkedServerUIDLength)
		if err != nil {
			return linkedServer{}, err
		}
		_, err = store.Exec(`INSERT INTO linked_servers (uid, base_url, alias) VALUES (?, ?, NULLIF(?, ''))`, uid, baseURL, alias)
		if err == nil {
			return linkedServer{uid: uid, baseURL: baseURL, alias: alias}, nil
		}
		var sqliteErr *sqlite.Error
		if errors.As(err, &sqliteErr) {
			switch sqliteErr.Code() {
			case sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY:
				continue
			case sqlite3.SQLITE_CONSTRAINT_UNIQUE:
				return linkedServer{}, errServerAlreadyLinked
			}
		}
		return linkedServer{}, err
	}
	return linkedServer{}, errors.New("could not generate a unique linked-server UID after 10 attempts")
}
