package huddles

import "context"

// NotificationTitle returns metadata only for non-archived, top-level huddles.
func (s *Store) NotificationTitle(ctx context.Context, uid string) (string, error) {
	var title string
	err := s.db.QueryRowContext(ctx, `
		SELECT title FROM huddles
		WHERE uid = ? AND deleted_at IS NULL AND archived = 0 AND parent_uid IS NULL`, uid).Scan(&title)
	return title, err
}
