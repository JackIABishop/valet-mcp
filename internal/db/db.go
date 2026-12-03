// Package db opens and migrates the Valet SQLite database.
package db

import (
	"database/sql"
	_ "embed"
	"fmt"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

//go:embed seed.sql
var seedSQL string

// Open opens the database at path, creating and migrating it if needed.
// The schema is idempotent on an existing database: applying it a second
// time is a no-op, so Open is safe to call on every start.
func Open(path string) (*sql.DB, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", path)

	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite at %q: %w", path, err)
	}

	if err := conn.Ping(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("connect to sqlite at %q: %w", path, err)
	}

	if err := migrate(conn); err != nil {
		conn.Close()
		return nil, fmt.Errorf("migrate %q: %w", path, err)
	}

	return conn, nil
}

// migrate applies the schema to a fresh database and the seed data always.
// Both are written to be safe to re-run.
func migrate(conn *sql.DB) error {
	var hasItems int
	err := conn.QueryRow(
		`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'items'`,
	).Scan(&hasItems)
	if err != nil {
		return fmt.Errorf("check for existing schema: %w", err)
	}

	if hasItems == 0 {
		if _, err := conn.Exec(schemaSQL); err != nil {
			return fmt.Errorf("apply schema: %w", err)
		}
	}

	// Reference data uses INSERT OR IGNORE throughout, so this tops up
	// a new category or direction without disturbing existing rows.
	if _, err := conn.Exec(seedSQL); err != nil {
		return fmt.Errorf("apply seed data: %w", err)
	}

	return nil
}

// LogChange records a change against an entity so "what changed, when, and
// what did it say before" stays answerable.
func LogChange(tx *sql.Tx, entityType string, entityID int64, action, note, source string) error {
	_, err := tx.Exec(
		`INSERT INTO change_log (entity_type, entity_id, action, note, source)
		 VALUES (?, ?, ?, ?, ?)`,
		entityType, entityID, action, note, source,
	)
	if err != nil {
		return fmt.Errorf("log %s change for %s %d: %w", action, entityType, entityID, err)
	}
	return nil
}
