package huddles

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	durable "github.com/dector/pwk/server/internal/pwkengine"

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
	UID            string          `json:"uid"`
	Title          string          `json:"title"`
	CWD            string          `json:"cwd"`
	Lifecycle      string          `json:"lifecycle"`
	Archived       bool            `json:"archived"`
	Completed      bool            `json:"completed"`
	ParentUID      string          `json:"parent_uid,omitempty"`
	ChainID        string          `json:"chain_id,omitempty"`
	ForkSourceUID  string          `json:"fork_source_uid,omitempty"`
	ForkEntryID    string          `json:"fork_entry_id,omitempty"`
	ChildCount     int             `json:"child_count"`
	Headless       bool            `json:"headless"`
	NeedsAttention bool            `json:"needs_attention"`
	Config         *durable.Config `json:"config"`
	ProjectWarning string          `json:"project_warning,omitempty"` // Recomputed on open, not stored.
	Notices        []Notice        `json:"notices"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

var errHuddleHasChildren = errors.New("cannot delete a huddle with sub-huddles")

type Store struct {
	db                *sql.DB
	locks             sync.Map
	activityObservers sync.Map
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
		return nil, &durable.Error{Code: "busy", Message: "huddle is busy"}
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

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Create(ctx context.Context, title, cwd string, config durable.Config) (Huddle, error) {
	return s.create(ctx, title, cwd, config, false, "")
}

type rowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *Store) create(ctx context.Context, title, cwd string, config durable.Config, headless bool, parentUID string) (Huddle, error) {
	huddle, err := insertHuddle(ctx, s.db, title, cwd, config, headless, parentUID)
	if err == nil && parentUID != "" {
		s.activityChanged()
	}
	return huddle, err
}

func insertHuddle(ctx context.Context, db rowQuerier, title, cwd string, config durable.Config, headless bool, parentUID string) (Huddle, error) {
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
		err = db.QueryRowContext(ctx, `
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
	(SELECT count(*) FROM huddles AS child WHERE child.parent_uid = huddles.uid AND child.deleted_at IS NULL),
	COALESCE((SELECT source_uid FROM huddle_forks WHERE destination_uid = huddles.uid AND completed = 1), ''),
	COALESCE((SELECT entry_id FROM huddle_forks WHERE destination_uid = huddles.uid AND completed = 1), ''),
	COALESCE((SELECT chain_id FROM huddle_chain_members WHERE huddle_uid = huddles.uid), '')`

func (s *Store) Get(ctx context.Context, uid string) (Huddle, error) {
	huddle, err := scanHuddle(s.db.QueryRowContext(ctx,
		`SELECT `+huddleColumns+` FROM huddles WHERE uid = ? AND deleted_at IS NULL`, uid))
	if err != nil {
		return Huddle{}, err
	}
	huddle.Notices, err = s.Notices(ctx, uid)
	return huddle, err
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
			return Huddle{}, &durable.Error{Code: "invalid_command", Message: "unsupported tool; available: read, bash, edit, write, worker"}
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
		return Huddle{}, &durable.Error{Code: "config_frozen", Message: "tools can only be added while the huddle is created"}
	}
	return huddle, err
}

// Start saves the resolved configuration together with the lifecycle transition.
func (s *Store) Start(ctx context.Context, uid string, config durable.Config) (Huddle, error) {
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
func (s *Store) EnsureConfig(ctx context.Context, uid string, config durable.Config) (Huddle, error) {
	configJSON, err := json.Marshal(config)
	if err != nil {
		return Huddle{}, fmt.Errorf("encode huddle config: %w", err)
	}
	return scanHuddle(s.db.QueryRowContext(ctx, `
		UPDATE huddles SET config = COALESCE(config, ?)
		WHERE uid = ? AND deleted_at IS NULL
		RETURNING `+huddleColumns, string(configJSON), uid))
}

// setHeadless changes classification without changing activity or list order.
func (s *Store) setHeadless(ctx context.Context, uid string, headless bool) error {
	return s.db.QueryRowContext(ctx, `
		UPDATE huddles SET headless = ?
		WHERE uid = ? AND deleted_at IS NULL AND archived = 0 AND parent_uid IS NULL
		RETURNING uid`, headless, uid).Scan(&uid)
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
	s.activityChanged()
	huddle.Notices, err = s.Notices(ctx, uid)
	return huddle, err
}

func (s *Store) childCounts(ctx context.Context, working []string) (total, running map[string]int, err error) {
	workingJSON, err := json.Marshal(working)
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT parent_uid, count(*), count(*) FILTER (WHERE uid IN (SELECT value FROM json_each(?)))
		FROM huddles WHERE deleted_at IS NULL AND parent_uid IS NOT NULL GROUP BY parent_uid`, string(workingJSON))
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	total, running = make(map[string]int), make(map[string]int)
	for rows.Next() {
		var uid string
		var count, active int
		if err := rows.Scan(&uid, &count, &active); err != nil {
			return nil, nil, err
		}
		total[uid] = count
		if active > 0 {
			running[uid] = active
		}
	}
	return total, running, rows.Err()
}

func (s *Store) queueProjects(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT uid, COALESCE(NULLIF(json_extract(config, '$.project_uuid'), ''),
		                     NULLIF(json_extract(config, '$.directory_key'), '')) AS workspace_key
		FROM huddles WHERE deleted_at IS NULL AND lifecycle = 'started' AND workspace_key IS NOT NULL`)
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
	result, err := s.db.ExecContext(ctx, `
		UPDATE huddles SET completed = 0, archived = 0, updated_at = ?
		WHERE uid = ? AND deleted_at IS NULL AND (completed OR archived)`, time.Now().UTC().Format(timestampLayout), uid)
	if err == nil {
		if count, _ := result.RowsAffected(); count != 0 {
			s.activityChanged()
		}
	}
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
		UPDATE huddles SET deleted_at = ?, updated_at = ?, share_token = NULL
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
	if err := tx.Commit(); err != nil {
		return err
	}
	s.activityChanged()
	return nil
}

func scanHuddle(row interface{ Scan(...any) error }) (Huddle, error) {
	huddle := Huddle{Notices: []Notice{}}
	var createdAt, updatedAt string
	var configJSON, parentUID sql.NullString
	if err := row.Scan(&huddle.UID, &huddle.Title, &huddle.CWD, &huddle.Lifecycle, &configJSON, &createdAt, &updatedAt, &huddle.Archived, &huddle.Completed, &huddle.Headless, &huddle.NeedsAttention, &parentUID, &huddle.ChildCount, &huddle.ForkSourceUID, &huddle.ForkEntryID, &huddle.ChainID); err != nil {
		return Huddle{}, err
	}
	huddle.ParentUID = parentUID.String
	if configJSON.Valid {
		huddle.Config = new(durable.Config)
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
