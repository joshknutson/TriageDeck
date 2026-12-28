package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

type StoredBrief struct {
	Provider         string    `json:"provider"`
	Summary          string    `json:"summary"`
	UrgentJSON       string    `json:"urgent_json"`
	EasyWinsJSON     string    `json:"easy_wins_json"`
	SlippingJSON     string    `json:"slipping_json"`
	ItemsHash        string    `json:"items_hash"`
	UrgentIDsJSON    string    `json:"urgent_ids_json"`
	UrgentAlert      bool      `json:"urgent_alert"`
	UrgentAlertCount int       `json:"urgent_alert_count"`
	ItemCount        int       `json:"item_count"`
	GeneratedAt      time.Time `json:"generated_at"`
}

func (s *Store) GetBrief(ctx context.Context) (*StoredBrief, error) {
	row := s.db.QueryRowContext(ctx, `SELECT provider, summary, urgent_json, easy_wins_json, slipping_json, items_hash, urgent_ids_json, urgent_alert, urgent_alert_count, item_count, generated_at FROM ai_briefs WHERE id = 1`)
	var brief StoredBrief
	var alert int
	var generated string
	if err := row.Scan(&brief.Provider, &brief.Summary, &brief.UrgentJSON, &brief.EasyWinsJSON, &brief.SlippingJSON, &brief.ItemsHash, &brief.UrgentIDsJSON, &alert, &brief.UrgentAlertCount, &brief.ItemCount, &generated); err != nil {
		if err == sql.ErrNoRows { return nil, nil }
		return nil, fmt.Errorf("get brief: %w", err)
	}
	brief.UrgentAlert = alert != 0
	parsed, err := parseTime(generated)
	if err != nil { return nil, fmt.Errorf("parse brief generated_at: %w", err) }
	brief.GeneratedAt = parsed
	return &brief, nil
}

func (s *Store) SaveBrief(ctx context.Context, brief *StoredBrief) error {
	if brief == nil { return nil }
	if brief.GeneratedAt.IsZero() { brief.GeneratedAt = time.Now().UTC() }
	_, err := s.db.ExecContext(ctx, `INSERT INTO ai_briefs (id, provider, summary, urgent_json, easy_wins_json, slipping_json, items_hash, urgent_ids_json, urgent_alert, urgent_alert_count, item_count, generated_at)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			provider = excluded.provider,
			summary = excluded.summary,
			urgent_json = excluded.urgent_json,
			easy_wins_json = excluded.easy_wins_json,
			slipping_json = excluded.slipping_json,
			items_hash = excluded.items_hash,
			urgent_ids_json = excluded.urgent_ids_json,
			urgent_alert = excluded.urgent_alert,
			urgent_alert_count = excluded.urgent_alert_count,
			item_count = excluded.item_count,
			generated_at = excluded.generated_at`, brief.Provider, brief.Summary, brief.UrgentJSON, brief.EasyWinsJSON, brief.SlippingJSON, brief.ItemsHash, brief.UrgentIDsJSON, boolToInt(brief.UrgentAlert), brief.UrgentAlertCount, brief.ItemCount, formatTime(brief.GeneratedAt))
	if err != nil { return fmt.Errorf("save brief: %w", err) }
	return nil
}

func (s *Store) ClearBriefUrgentAlert(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE ai_briefs SET urgent_alert = 0, urgent_alert_count = 0 WHERE id = 1`)
	if err != nil { return fmt.Errorf("clear brief urgent alert: %w", err) }
	return nil
}