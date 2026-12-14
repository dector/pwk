package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Store owns the guest's SQLite connections. The guest event loop is the
// sole caller until it stops, at which point the host can close the store.
// A single connection per key leaves transaction ownership in the guest.
type Store struct {
	dataDir   string
	databases map[string]database
}

func New(dataDir string) *Store {
	return &Store{dataDir: dataDir, databases: make(map[string]database)}
}

// Close releases any connections the guest left open.
func (s *Store) Close() {
	for key, db := range s.databases {
		_ = db.close()
		delete(s.databases, key)
	}
}

type database struct {
	db   *sql.DB
	conn *sql.Conn
}

func (d database) close() error { return errors.Join(d.conn.Close(), d.db.Close()) }

var (
	conversationKey = regexp.MustCompile(`^[0-9a-f]{64}$`)
	huddleID        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	projectKey      = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	directoryKey    = regexp.MustCompile(`^dir-[0-9a-f]{64}$`)
)

// Keep the host ABI at four strings. The reserved prefix distinguishes a
// workspace key from an otherwise identical legacy huddle ID.
func databasePath(dataDir, key string) (string, error) {
	if id, ok := strings.CutPrefix(key, "conversation:"); ok {
		if !conversationKey.MatchString(id) {
			return "", errors.New("invalid conversation key")
		}
		return filepath.Join(dataDir, "conversations", id, "session.sqlite"), nil
	}
	if route, ok := strings.CutPrefix(key, "workspace:"); ok {
		switch {
		case projectKey.MatchString(route):
			return filepath.Join(dataDir, "projects", route, "agent.sqlite"), nil
		case directoryKey.MatchString(route):
			return filepath.Join(dataDir, "directories", route, "agent.sqlite"), nil
		default:
			return "", errors.New("invalid workspace key")
		}
	}
	if !huddleID.MatchString(key) {
		return "", errors.New("invalid huddle ID")
	}
	return filepath.Join(dataDir, key, "agent.sqlite"), nil
}

func databaseExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("database path is not a regular file")
	}
	return true, nil
}

// Call handles a guest SQL operation. Parameters and results use JSON-compatible scalar values.
func (s *Store) Call(ctx context.Context, key, op, statement, params string) (any, error) {
	path, err := databasePath(s.dataDir, key)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	d, exists := s.databases[key]
	switch op {
	case "exists":
		return databaseExists(path)
	case "open", "openExisting", "openReadOnly":
		if exists {
			return nil, errors.New("database already open")
		}
		mode := "rwc"
		if op != "open" {
			found, err := databaseExists(path)
			if err != nil || !found {
				return false, err
			}
			// Use SQLite's no-create mode too, in case the file disappears
			// between stat and the driver opening it.
			mode = "rw"
			if op == "openReadOnly" {
				mode = "ro"
			}
		}
		if len(s.databases) >= 128 {
			return nil, errors.New("embedded engine open database limit exceeded")
		}
		if op == "open" {
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return nil, err
			}
		}
		dsn := url.URL{Scheme: "file", Path: path, RawQuery: "mode=" + mode}
		db, err := sql.Open("sqlite", dsn.String())
		if err != nil {
			return nil, err
		}
		conn, err := db.Conn(ctx)
		if err != nil {
			db.Close()
			return nil, err
		}
		d = database{db, conn}
		pragmas := "PRAGMA busy_timeout=1000;"
		if mode != "ro" {
			pragmas += " PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA foreign_keys=ON;"
		}
		if _, err := conn.ExecContext(ctx, pragmas); err != nil {
			d.close()
			return nil, err
		}
		s.databases[key] = d
		return true, nil
	case "close":
		if !exists {
			return nil, nil
		}
		delete(s.databases, key)
		return nil, d.close()
	default:
		if !exists {
			return nil, errors.New("database is not open")
		}
		return executeSQL(ctx, d.conn, op, statement, params)
	}
}

func executeSQL(ctx context.Context, conn *sql.Conn, op, statement, params string) (any, error) {
	var args []any
	d := json.NewDecoder(strings.NewReader(params))
	d.UseNumber()
	if err := d.Decode(&args); err != nil {
		return nil, err
	}
	for i, v := range args {
		switch n := v.(type) {
		case nil, string:
		case json.Number:
			if val, err := n.Int64(); err == nil {
				args[i] = val
			} else if val, err := n.Float64(); err == nil {
				args[i] = val
			} else {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("unsupported SQL parameter: %T", n)
		}
	}
	switch op {
	case "run":
		result, err := conn.ExecContext(ctx, statement, args...)
		if err != nil {
			return nil, err
		}
		return result.RowsAffected()
	case "query":
		rows, err := conn.QueryContext(ctx, statement, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		columns, err := rows.Columns()
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0)
		for rows.Next() {
			data, targets := make([]any, len(columns)), make([]any, len(columns))
			for i := range data {
				targets[i] = &data[i]
			}
			if err := rows.Scan(targets...); err != nil {
				return nil, err
			}
			row := make(map[string]any, len(columns))
			for i, col := range columns {
				switch v := data[i].(type) {
				case nil, string, float64:
					row[col] = v
				case int64:
					if v < -(1<<53)+1 || v > (1<<53)-1 {
						return nil, fmt.Errorf("SQL integer is not JS-safe: %d", v)
					}
					row[col] = v
				default:
					return nil, fmt.Errorf("unsupported SQL column: %T", v)
				}
			}
			out = append(out, row)
		}
		return out, rows.Err()
	default:
		return nil, fmt.Errorf("unknown SQL op: %s", op)
	}
}
