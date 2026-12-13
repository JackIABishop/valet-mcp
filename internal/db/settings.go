package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
)

// Setting keys. Each is optional: an absent key means the built-in default.
const (
	// SettingInstructions replaces the server instructions the assistant
	// reads at connection time. Use it for anything about the owner that the
	// assistant should know before calling a tool: their name, where to look
	// up the weather, what to do once a fit is confirmed.
	SettingInstructions = "instructions"

	// SettingFitDateFormat is how the fit card writes its date line:
	// "iso" (2026-12-13, the default), "dmy" (13/12/2026) or "mdy" (12/13/2026).
	SettingFitDateFormat = "fit.date_format"

	// SettingFitLabels renames roles on the fit card, as a JSON object of
	// role to label: {"wearable": "Tracker"}.
	SettingFitLabels = "fit.labels"
)

// KnownSettings lists every key Valet reads, with a one-line description, for
// `valet config list` and for rejecting typos.
var KnownSettings = map[string]string{
	SettingInstructions:  "server instructions shown to the assistant at connection time",
	SettingFitDateFormat: `fit card date format: "iso", "dmy" or "mdy"`,
	SettingFitLabels:     `JSON object renaming fit card roles, e.g. {"wearable":"Tracker"}`,
}

// ErrUnknownSetting is returned for a key Valet does not read.
var ErrUnknownSetting = errors.New("unknown setting")

// GetSetting returns the value for key, and whether it is set.
func GetSetting(ctx context.Context, conn *sql.DB, key string) (string, bool, error) {
	var v string
	err := conn.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read setting %q: %w", key, err)
	}
	return v, true, nil
}

// SetSetting stores value under key. Only keys in KnownSettings are accepted.
func SetSetting(ctx context.Context, conn *sql.DB, key, value string) error {
	if _, ok := KnownSettings[key]; !ok {
		return fmt.Errorf("%w %q", ErrUnknownSetting, key)
	}
	_, err := conn.ExecContext(ctx, `
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = datetime('now')`,
		key, value)
	if err != nil {
		return fmt.Errorf("write setting %q: %w", key, err)
	}
	return nil
}

// UnsetSetting removes key, restoring the default.
func UnsetSetting(ctx context.Context, conn *sql.DB, key string) error {
	if _, ok := KnownSettings[key]; !ok {
		return fmt.Errorf("%w %q", ErrUnknownSetting, key)
	}
	if _, err := conn.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key); err != nil {
		return fmt.Errorf("remove setting %q: %w", key, err)
	}
	return nil
}

// Settings returns every stored setting, sorted by key.
func Settings(ctx context.Context, conn *sql.DB) ([][2]string, error) {
	rows, err := conn.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return nil, fmt.Errorf("read settings: %w", err)
	}
	defer rows.Close()

	var out [][2]string
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, fmt.Errorf("scan setting: %w", err)
		}
		out = append(out, [2]string{k, v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out, rows.Err()
}
