// Package repository stores alerts in SQLite.
package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/rajatdubey1019-prog/tickwatch/app/alerts"
)

// Repository persists alerts.
type Repository struct{ db *sql.DB }

// New returns a repository on db.
func New(db *sql.DB) *Repository { return &Repository{db: db} }

// InsertTx stores alerts inside tx, so they commit together with rule state.
func (r *Repository) InsertTx(ctx context.Context, tx *sql.Tx, list []alerts.Alert) error {
	if len(list) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO alerts (alert_id, user_id, rule_id, symbol, triggered_at, received_at, detected_at, vals) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare alert insert: %w", err)
	}
	defer stmt.Close()
	for _, a := range list {
		vals, err := json.Marshal(a.Values)
		if err != nil {
			return err
		}
		if _, err := stmt.ExecContext(ctx, a.ID, a.UserID, a.RuleID, a.Symbol, a.TriggeredAt.UnixMicro(), a.ReceivedAt.UnixMicro(), a.DetectedAt.UnixMicro(), string(vals)); err != nil {
			return fmt.Errorf("insert alert: %w", err)
		}
	}
	return nil
}

// ListSince returns a user's alerts detected at or after since, oldest first.
func (r *Repository) ListSince(ctx context.Context, userID string, since time.Time, limit int) ([]alerts.Alert, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT alert_id, rule_id, symbol, triggered_at, received_at, detected_at, vals FROM alerts
		 WHERE user_id = ? AND detected_at >= ? ORDER BY detected_at, seq LIMIT ?`,
		userID, since.UnixMicro(), limit)
	if err != nil {
		return nil, fmt.Errorf("query alerts: %w", err)
	}
	defer rows.Close()
	out := []alerts.Alert{}
	for rows.Next() {
		var (
			a             alerts.Alert
			trig, rec, de int64
			vals          string
		)
		if err := rows.Scan(&a.ID, &a.RuleID, &a.Symbol, &trig, &rec, &de, &vals); err != nil {
			return nil, err
		}
		a.UserID = userID
		a.TriggeredAt = time.UnixMicro(trig).UTC()
		if rec > 0 {
			a.ReceivedAt = time.UnixMicro(rec).UTC()
		}
		a.DetectedAt = time.UnixMicro(de).UTC()
		_ = json.Unmarshal([]byte(vals), &a.Values)
		out = append(out, a)
	}
	return out, rows.Err()
}
