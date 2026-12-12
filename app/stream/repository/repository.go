// Package repository persists stream evaluation state together with alerts.
package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/rajatdubey1019-prog/tickwatch/app/alerts"
	alertrepo "github.com/rajatdubey1019-prog/tickwatch/app/alerts/repository"
)

// RuleState is one rule's encoded state for one symbol.
type RuleState struct {
	RuleID string
	Symbol string
	Data   []byte
}

// SymbolState is one symbol's encoded candles and last tick.
type SymbolState struct {
	Symbol string
	Data   []byte
}

// Repository stores stream state.
type Repository struct {
	db     *sql.DB
	alerts *alertrepo.Repository
}

// New returns a repository on db.
func New(db *sql.DB, alerts *alertrepo.Repository) *Repository {
	return &Repository{db: db, alerts: alerts}
}

// Save commits alerts and states in one transaction: an alert is saved
// exactly when the state that says it fired is saved.
func (r *Repository) Save(ctx context.Context, list []alerts.Alert, rules []RuleState, symbols []SymbolState) error {
	if len(list) == 0 && len(rules) == 0 && len(symbols) == 0 {
		return nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := r.alerts.InsertTx(ctx, tx, list); err != nil {
		return err
	}
	if len(rules) > 0 {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO rule_state (rule_id, symbol, data) VALUES (?, ?, ?)
			ON CONFLICT (rule_id, symbol) DO UPDATE SET data = excluded.data`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, s := range rules {
			if _, err := stmt.ExecContext(ctx, s.RuleID, s.Symbol, s.Data); err != nil {
				return fmt.Errorf("save rule state: %w", err)
			}
		}
	}
	if len(symbols) > 0 {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO symbol_state (symbol, data) VALUES (?, ?)
			ON CONFLICT (symbol) DO UPDATE SET data = excluded.data`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, s := range symbols {
			if _, err := stmt.ExecContext(ctx, s.Symbol, s.Data); err != nil {
				return fmt.Errorf("save symbol state: %w", err)
			}
		}
	}
	return tx.Commit()
}

// LoadSymbols returns every saved symbol state.
func (r *Repository) LoadSymbols(ctx context.Context) ([]SymbolState, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT symbol, data FROM symbol_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SymbolState
	for rows.Next() {
		var s SymbolState
		if err := rows.Scan(&s.Symbol, &s.Data); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// LoadRules returns every saved rule state.
func (r *Repository) LoadRules(ctx context.Context) ([]RuleState, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT rule_id, symbol, data FROM rule_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RuleState
	for rows.Next() {
		var s RuleState
		if err := rows.Scan(&s.RuleID, &s.Symbol, &s.Data); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
