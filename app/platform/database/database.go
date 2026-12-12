// Package database opens the SQLite store and applies the schema.
package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

const schema = `
CREATE TABLE IF NOT EXISTS rules (
	rule_id    TEXT PRIMARY KEY,
	user_id    TEXT NOT NULL,
	name       TEXT NOT NULL,
	symbols    TEXT NOT NULL,
	condition  TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS rules_user ON rules(user_id, created_at);

CREATE TABLE IF NOT EXISTS alerts (
	seq          INTEGER PRIMARY KEY AUTOINCREMENT,
	alert_id     TEXT NOT NULL UNIQUE,
	user_id      TEXT NOT NULL,
	rule_id      TEXT NOT NULL,
	symbol       TEXT NOT NULL,
	triggered_at INTEGER NOT NULL,
	detected_at  INTEGER NOT NULL,
	vals         TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS alerts_user ON alerts(user_id, detected_at);

CREATE TABLE IF NOT EXISTS rule_state (
	rule_id TEXT NOT NULL,
	symbol  TEXT NOT NULL,
	data    BLOB NOT NULL,
	PRIMARY KEY (rule_id, symbol)
);

CREATE TABLE IF NOT EXISTS symbol_state (
	symbol TEXT PRIMARY KEY,
	data   BLOB NOT NULL
);
`

// Open opens (creating if needed) the database at path and applies the schema.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	// One connection serializes writers and avoids SQLITE_BUSY.
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	return db, nil
}
