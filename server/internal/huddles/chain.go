package huddles

import (
	"context"
	"fmt"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

const handoffNotChainTail = "handoff_not_chain_tail"

func handoffChain(ctx context.Context, db rowQuerier, sourceUID string) (string, error) {
	var chainID, tailUID string
	err := db.QueryRowContext(ctx, `
		SELECT COALESCE(source.chain_id, ''), COALESCE((
			SELECT member.huddle_uid
			FROM huddle_chain_members AS member JOIN huddles AS h ON h.uid = member.huddle_uid
			WHERE member.chain_id = source.chain_id AND h.deleted_at IS NULL
			ORDER BY member.position DESC LIMIT 1
		), huddles.uid)
		FROM huddles LEFT JOIN huddle_chain_members AS source ON source.huddle_uid = huddles.uid
		WHERE huddles.uid = ? AND huddles.deleted_at IS NULL AND huddles.lifecycle = 'started'`, sourceUID).Scan(&chainID, &tailUID)
	if err != nil {
		return "", err
	}
	if tailUID != sourceUID {
		return "", &durable.Error{Code: handoffNotChainTail, Message: fmt.Sprintf("Only the latest huddle in a chain can hand off. Continue from huddle %s.", tailUID)}
	}
	return chainID, nil
}

// createHandoff adds the destination and its chain membership together, so
// concurrent requests cannot extend the same tail twice.
func (s *Store) createHandoff(ctx context.Context, sourceUID, title, cwd string, config durable.Config) (Huddle, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Huddle{}, err
	}
	defer tx.Rollback()

	chainID, err := handoffChain(ctx, tx, sourceUID)
	if err != nil {
		return Huddle{}, err
	}
	if chainID == "" {
		chainID = sourceUID
		if _, err := tx.ExecContext(ctx, `INSERT INTO huddle_chain_members (huddle_uid, chain_id, position) VALUES (?, ?, 1)`, sourceUID, chainID); err != nil {
			return Huddle{}, err
		}
	}
	destination, err := insertHuddle(ctx, tx, title, cwd, config, false, "", false)
	if err != nil {
		return Huddle{}, err
	}
	// Keep positions reserved even after a huddle is deleted.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO huddle_chain_members (huddle_uid, chain_id, position)
		SELECT ?, ?, MAX(position) + 1 FROM huddle_chain_members WHERE chain_id = ?`, destination.UID, chainID, chainID); err != nil {
		return Huddle{}, err
	}
	if err := tx.Commit(); err != nil {
		return Huddle{}, err
	}
	destination.ChainID = chainID
	return destination, nil
}
