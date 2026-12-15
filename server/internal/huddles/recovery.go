package huddles

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

// ResolveProjectRecovery loads the saved configs for the entire requested batch.
func (s *Store) ResolveProjectRecovery(ctx context.Context, request durable.RecoveryRequest) (map[string]durable.Config, error) {
	configs := make(map[string]durable.Config, len(request.RouteIDs))
	for _, uid := range request.RouteIDs {
		loadCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		config, err := s.projectRecoveryConfig(loadCtx, request.WorkspaceKey, uid)
		cancel()
		if err != nil {
			slog.Error("load project recovery config", "uid", uid, "error", err)
			return nil, &durable.Error{Code: "configuration", Message: "could not load saved configuration for project recovery"}
		}
		configs[uid] = config
	}
	return configs, nil
}

// Include soft-deleted rows: deletion does not interrupt an admitted run.
func (s *Store) projectRecoveryConfig(ctx context.Context, workspaceKey, uid string) (durable.Config, error) {
	var data string
	var config durable.Config
	err := s.db.QueryRowContext(ctx, `SELECT config FROM huddles WHERE uid = ? AND lifecycle = 'started' AND config IS NOT NULL`, uid).Scan(&data)
	if err != nil {
		return config, err
	}
	if err := json.Unmarshal([]byte(data), &config); err != nil {
		return config, err
	}
	if config.WorkspaceKey() != workspaceKey {
		return durable.Config{}, errors.New("recovery config belongs to a different project")
	}
	// Read the pending receipt before the worker resumes a recovered run. The
	// chat path settles the journal under the huddle lock.
	pending, committed, err := s.lookupToolSend(ctx, uid, config.WorkspaceKey())
	if err != nil {
		return durable.Config{}, err
	}
	if committed {
		pending.patch.apply(&config)
	}
	return config, nil
}
