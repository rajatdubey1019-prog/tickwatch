// Package repository persists live daily evaluation state with its alerts.
package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/rajatdubey1019-prog/tickwatch/app/alerts"
	alertrepo "github.com/rajatdubey1019-prog/tickwatch/app/alerts/repository"
)

// State is one daily rule's encoded state for one symbol.
type State struct {
	RuleID string
	Symbol string
	Data   []byte
}

// Repository stores daily state.
type Repository struct {
	db     *sql.DB
	alerts *alertrepo.Repository
}

// New returns a repository on db.
func New(db *sql.DB, alerts *alertrepo.Repository) *Repository {
	return &Repository{db: db, alerts: alerts}
}

// Save commits alerts and the state that produced them in one transaction.
func (r *Repository) Save(ctx context.Context, list []alerts.Alert, st State) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := r.alerts.InsertTx(ctx, tx, list); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO daily_state (rule_id, symbol, data) VALUES (?, ?, ?)
		ON CONFLICT (rule_id, symbol) DO UPDATE SET data = excluded.data`, st.RuleID, st.Symbol, st.Data); err != nil {
		return fmt.Errorf("save daily state: %w", err)
	}
	return tx.Commit()
}

// LoadAll returns every saved daily state.
func (r *Repository) LoadAll(ctx context.Context) ([]State, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT rule_id, symbol, data FROM daily_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []State
	for rows.Next() {
		var s State
		if err := rows.Scan(&s.RuleID, &s.Symbol, &s.Data); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
