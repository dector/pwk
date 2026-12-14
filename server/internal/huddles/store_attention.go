package huddles

import (
	"context"
)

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
	if count > 0 {
		s.activityChanged()
	}
	return count > 0, err
}
