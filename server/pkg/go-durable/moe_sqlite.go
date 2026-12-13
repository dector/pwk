package durable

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

// The guest uses JSON text and scalar SQLite values, not BLOBs or JS BigInts.
// A single connection per store leaves transaction ownership in the guest.
type moeDatabase struct {
	db   *sql.DB
	conn *sql.Conn
}

func (d moeDatabase) close() error { return errors.Join(d.conn.Close(), d.db.Close()) }

var (
	moeHuddleID     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	moeProjectKey   = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	moeDirectoryKey = regexp.MustCompile(`^dir-[0-9a-f]{64}$`)
)

// Keep the host ABI at four strings. The reserved prefix distinguishes a
// workspace key from an otherwise identical legacy huddle ID.
func moeDatabasePath(dataDir, key string) (string, error) {
	if route, ok := strings.CutPrefix(key, "workspace:"); ok {
		switch {
		case moeProjectKey.MatchString(route):
			return filepath.Join(dataDir, "projects", route, "agent.sqlite"), nil
		case moeDirectoryKey.MatchString(route):
			return filepath.Join(dataDir, "directories", route, "agent.sqlite"), nil
		default:
			return "", errors.New("invalid workspace key")
		}
	}
	if !moeHuddleID.MatchString(key) {
		return "", errors.New("invalid huddle ID")
	}
	return filepath.Join(dataDir, key, "agent.sqlite"), nil
}

func moeDatabaseExists(path string) (bool, error) {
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

func (m *moeProcess) sql(key, op, statement, params string) (any, error) {
	path, err := moeDatabasePath(m.dataDir, key)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(m.ctx, 5*time.Second)
	defer cancel()
	d, exists := m.databases[key]
	switch op {
	case "exists":
		return moeDatabaseExists(path)
	case "open", "openExisting", "openReadOnly":
		if exists {
			return nil, errors.New("database already open")
		}
		mode := "rwc"
		if op != "open" {
			found, err := moeDatabaseExists(path)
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
		if len(m.databases) >= 128 {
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
		d = moeDatabase{db, conn}
		pragmas := "PRAGMA busy_timeout=1000;"
		if mode != "ro" {
			pragmas += " PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA foreign_keys=ON;"
		}
		if _, err := conn.ExecContext(ctx, pragmas); err != nil {
			d.close()
			return nil, err
		}
		m.databases[key] = d
		return true, nil
	case "close":
		if !exists {
			return nil, nil
		}
		delete(m.databases, key)
		return nil, d.close()
	default:
		if !exists {
			return nil, errors.New("database is not open")
		}
		return executeMoeSQL(ctx, d.conn, op, statement, params)
	}
}

func executeMoeSQL(ctx context.Context, conn *sql.Conn, op, statement, params string) (any, error) {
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
