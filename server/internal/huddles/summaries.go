package huddles

import (
	"context"
	"time"
)

type Summary struct {
	UID         string
	Title       string
	CWD         string
	ProjectID   string
	ProjectName string
	CreatedAt   time.Time
	HasDraft    bool
	IsArchived  bool
	IsCompleted bool
	IsHeadless  bool
}

// ListSummaries lists non-deleted huddles without loading their notices, full
// config, or draft contents. An empty projectID leaves the list unfiltered.
func (s *Store) ListSummaries(ctx context.Context, projectID string) ([]Summary, error) {
	// Use the same Unicode whitespace set as strings.TrimSpace for draft presence.
	const query = `WITH summaries AS (
		SELECT uid, title, cwd, created_at, archived, completed, headless,
			COALESCE(TRIM(json_extract(config, '$.project_name')), '') AS project_name,
			COALESCE(NULLIF(json_extract(config, '$.project_uuid'), ''),
				CASE WHEN TRIM(json_extract(config, '$.project_name')) <> ''
					THEN NULLIF(json_extract(config, '$.directory_key'), '') END, '') AS project_id,
			TRIM(draft_text, char(9,10,11,12,13,32,133,160,5760,
				8192,8193,8194,8195,8196,8197,8198,8199,8200,8201,8202,
				8232,8233,8239,8287,12288)) <> '' AS has_draft
		FROM huddles WHERE deleted_at IS NULL
	)
	SELECT uid, title, cwd, project_id, project_name, created_at, has_draft, archived, completed, headless
	FROM summaries WHERE ?1 = '' OR project_id = ?1
	ORDER BY completed, created_at DESC, uid`
	rows, err := s.db.QueryContext(ctx, query, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var summaries []Summary
	for rows.Next() {
		var item Summary
		var createdAt string
		if err := rows.Scan(&item.UID, &item.Title, &item.CWD, &item.ProjectID, &item.ProjectName, &createdAt,
			&item.HasDraft, &item.IsArchived, &item.IsCompleted, &item.IsHeadless); err != nil {
			return nil, err
		}
		item.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt)
		if err != nil {
			return nil, err
		}
		summaries = append(summaries, item)
	}
	return summaries, rows.Err()
}
