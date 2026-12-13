// Package db opens and migrates the wardrobe database.
package db

import (
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

//go:embed seed.sql
var seedSQL string

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Open opens the database at path, creating and migrating it if needed.
// Safe to call on every start: a database already at the latest version is
// left untouched apart from topping up reference data.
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

// migration is one numbered schema change. Version 1 is schema.sql itself.
type migration struct {
	version int
	name    string
	sql     string
}

// migrations returns the embedded migrations in version order. File names are
// NNNN_description.sql; the number is the version the database reaches once
// that file has been applied.
func migrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return nil, fmt.Errorf("read embedded migrations: %w", err)
	}

	out := make([]migration, 0, len(entries))
	for _, e := range entries {
		prefix, _, ok := strings.Cut(e.Name(), "_")
		if !ok {
			return nil, fmt.Errorf("migration %q: name must be NNNN_description.sql", e.Name())
		}
		version, err := strconv.Atoi(prefix)
		if err != nil || version < 2 {
			return nil, fmt.Errorf("migration %q: version must be a number from 2 up", e.Name())
		}
		body, err := migrationFiles.ReadFile(path.Join("migrations", e.Name()))
		if err != nil {
			return nil, fmt.Errorf("read migration %q: %w", e.Name(), err)
		}
		out = append(out, migration{version: version, name: e.Name(), sql: string(body)})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	for i, m := range out {
		if want := i + 2; m.version != want {
			return nil, fmt.Errorf("migration %q: expected version %d; versions must be contiguous", m.name, want)
		}
	}
	return out, nil
}

// LatestVersion is the schema version a freshly migrated database reports.
func LatestVersion() (int, error) {
	ms, err := migrations()
	if err != nil {
		return 0, err
	}
	return len(ms) + 1, nil
}

// migrate brings the database to the latest version. The version is kept in
// SQLite's user_version, so every step runs exactly once and in order, each in
// its own transaction alongside the version bump that records it.
func migrate(conn *sql.DB) error {
	ms, err := migrations()
	if err != nil {
		return err
	}

	version, err := schemaVersion(conn)
	if err != nil {
		return err
	}

	if version == 0 {
		// Databases from before versioning have the schema but report 0.
		// Their later additions were written as IF NOT EXISTS, so treating
		// them as version 1 and replaying from there is safe.
		var hasItems int
		if err := conn.QueryRow(
			`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'items'`,
		).Scan(&hasItems); err != nil {
			return fmt.Errorf("check for existing schema: %w", err)
		}
		if hasItems == 0 {
			if _, err := conn.Exec(schemaSQL); err != nil {
				return fmt.Errorf("apply schema: %w", err)
			}
		}
		if _, err := conn.Exec(`PRAGMA user_version = 1`); err != nil {
			return fmt.Errorf("record schema version: %w", err)
		}
		version = 1
	}

	latest := len(ms) + 1
	if version > latest {
		return fmt.Errorf("database is at schema version %d, newer than this binary understands (%d); upgrade valet", version, latest)
	}

	for _, m := range ms {
		if m.version <= version {
			continue
		}
		if err := apply(conn, m); err != nil {
			return err
		}
	}

	// Reference data uses INSERT OR IGNORE throughout, so this tops up a new
	// category without disturbing existing rows or anyone's own timings.
	if _, err := conn.Exec(seedSQL); err != nil {
		return fmt.Errorf("apply seed data: %w", err)
	}

	return nil
}

func apply(conn *sql.DB, m migration) error {
	tx, err := conn.Begin()
	if err != nil {
		return fmt.Errorf("begin migration %s: %w", m.name, err)
	}
	defer tx.Rollback()

	if _, err := tx.Exec(m.sql); err != nil {
		return fmt.Errorf("apply migration %s: %w", m.name, err)
	}
	// PRAGMA takes no bound parameters; the version is an int we parsed.
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", m.version)); err != nil {
		return fmt.Errorf("record migration %s: %w", m.name, err)
	}
	return tx.Commit()
}

func schemaVersion(conn *sql.DB) (int, error) {
	var v int
	if err := conn.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	return v, nil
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
