package db

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestFreshDatabaseReachesTheLatestVersion(t *testing.T) {
	conn := openTemp(t)
	latest, err := LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	if got := userVersion(t, conn); got != latest {
		t.Errorf("user_version = %d, want %d", got, latest)
	}
}

// A database written before migrations were versioned reports user_version 0
// but already has the schema. It must be upgraded in place, not rebuilt.
func TestUnversionedDatabaseIsUpgradedInPlace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(schemaSQL); err != nil {
		t.Fatalf("build legacy schema: %v", err)
	}
	if _, err := legacy.Exec(`
		INSERT INTO category_defaults (category, cooldown_days, stale_days) VALUES ('whoop_band', 2, 30);
		INSERT INTO items (id, name, category) VALUES (1, 'Black band', 'whoop_band');
		INSERT INTO outfits (id, worn_on) VALUES (1, '2026-01-01');
		INSERT INTO outfit_items (outfit_id, item_id, role) VALUES (1, 1, 'whoop');`); err != nil {
		t.Fatalf("seed legacy rows: %v", err)
	}
	legacy.Close()

	conn, err := Open(path)
	if err != nil {
		t.Fatalf("open legacy database: %v", err)
	}
	defer conn.Close()

	var category, role string
	var cooldown int
	if err := conn.QueryRow(`
		SELECT i.category, c.cooldown_days, oi.role
		FROM items i
		JOIN category_defaults c ON c.category = i.category
		JOIN outfit_items oi ON oi.item_id = i.id
		WHERE i.id = 1`).Scan(&category, &cooldown, &role); err != nil {
		t.Fatalf("read migrated item: %v", err)
	}
	if category != "wearable" || role != "wearable" {
		t.Errorf("category, role = %q, %q; want wearable, wearable", category, role)
	}
	if cooldown != 2 {
		t.Errorf("cooldown_days = %d, want the old category's 2 carried across", cooldown)
	}

	var old int
	conn.QueryRow(`SELECT count(*) FROM category_defaults WHERE category = 'whoop_band'`).Scan(&old)
	if old != 0 {
		t.Error("whoop_band should be gone after migrating")
	}
	for _, table := range []string{"web_sessions", "settings"} {
		var n int
		conn.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n)
		if n != 1 {
			t.Errorf("table %s missing after upgrade", table)
		}
	}
}

func TestReopeningIsANoOp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "valet.db")
	for i := 0; i < 3; i++ {
		conn, err := Open(path)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		conn.Close()
	}
}

func TestNewerDatabaseIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "future.db")
	conn, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	conn.Exec(`PRAGMA user_version = 999`)
	conn.Close()

	if conn, err := Open(path); err == nil {
		conn.Close()
		t.Fatal("opening a database from a newer valet should fail rather than guess")
	}
}

func TestSettingsRoundTripAndRejectUnknownKeys(t *testing.T) {
	conn := openTemp(t)
	ctx := t.Context()

	if err := SetSetting(ctx, conn, SettingFitDateFormat, "dmy"); err != nil {
		t.Fatal(err)
	}
	if err := SetSetting(ctx, conn, SettingFitDateFormat, "mdy"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := GetSetting(ctx, conn, SettingFitDateFormat); !ok || v != "mdy" {
		t.Errorf("got %q, %v; want mdy, true", v, ok)
	}
	if err := SetSetting(ctx, conn, "fit.date_fromat", "dmy"); err == nil {
		t.Error("a misspelt key should be rejected, not silently stored")
	}
	if err := UnsetSetting(ctx, conn, SettingFitDateFormat); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := GetSetting(ctx, conn, SettingFitDateFormat); ok {
		t.Error("setting still present after unset")
	}
}

func openTemp(t *testing.T) *sql.DB {
	t.Helper()
	conn, err := Open(filepath.Join(t.TempDir(), "valet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func userVersion(t *testing.T, conn *sql.DB) int {
	t.Helper()
	var v int
	if err := conn.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}
