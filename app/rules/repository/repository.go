// Package repository stores rules in SQLite.
package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/rajatdubey1019-prog/tickwatch/app/rules"
)

// ErrNotFound means no such rule for that user.
var ErrNotFound = errors.New("rule not found")

// Repository persists rules.
type Repository struct{ db *sql.DB }

// New returns a repository on db.
func New(db *sql.DB) *Repository { return &Repository{db: db} }

// Insert stores a new rule.
func (r *Repository) Insert(ctx context.Context, rule *rules.Rule) error {
	symbols, err := json.Marshal(rule.Symbols)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO rules (rule_id, user_id, name, symbols, condition, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		rule.ID, rule.UserID, rule.Name, string(symbols), string(rule.Condition), rule.CreatedAt.UnixMicro())
	if err != nil {
		return fmt.Errorf("insert rule: %w", err)
	}
	return nil
}

// ListByUser returns a user's rules, oldest first.
func (r *Repository) ListByUser(ctx context.Context, userID string) ([]*rules.Rule, error) {
	return r.query(ctx, `SELECT rule_id, user_id, name, symbols, condition, created_at FROM rules WHERE user_id = ? ORDER BY created_at`, userID)
}

// All returns every rule, for loading at startup.
func (r *Repository) All(ctx context.Context) ([]*rules.Rule, error) {
	return r.query(ctx, `SELECT rule_id, user_id, name, symbols, condition, created_at FROM rules ORDER BY created_at`)
}

// Get returns one of a user's rules.
func (r *Repository) Get(ctx context.Context, userID, ruleID string) (*rules.Rule, error) {
	list, err := r.query(ctx, `SELECT rule_id, user_id, name, symbols, condition, created_at FROM rules WHERE user_id = ? AND rule_id = ?`, userID, ruleID)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return list[0], nil
}

// Delete removes one of a user's rules and its evaluation state.
func (r *Repository) Delete(ctx context.Context, userID, ruleID string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `DELETE FROM rules WHERE user_id = ? AND rule_id = ?`, userID, ruleID)
	if err != nil {
		return fmt.Errorf("delete rule: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	for _, table := range []string{"rule_state", "daily_state"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE rule_id = ?`, ruleID); err != nil {
			return fmt.Errorf("delete %s: %w", table, err)
		}
	}
	return tx.Commit()
}

func (r *Repository) query(ctx context.Context, q string, args ...any) ([]*rules.Rule, error) {
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query rules: %w", err)
	}
	defer rows.Close()
	var out []*rules.Rule
	for rows.Next() {
		var (
			rule             rules.Rule
			symbols, cond    string
			createdAtMicrosc int64
		)
		if err := rows.Scan(&rule.ID, &rule.UserID, &rule.Name, &symbols, &cond, &createdAtMicrosc); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(symbols), &rule.Symbols); err != nil {
			return nil, fmt.Errorf("rule %s symbols: %w", rule.ID, err)
		}
		rule.Condition = json.RawMessage(cond)
		rule.CreatedAt = time.UnixMicro(createdAtMicrosc).UTC()
		out = append(out, &rule)
	}
	return out, rows.Err()
}
