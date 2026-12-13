package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The subcommands a new user runs first, end to end: build the demo, export
// it, import the export into a fresh database, then configure it.
func TestFirstRunCommands(t *testing.T) {
	dir := t.TempDir()
	demo := filepath.Join(dir, "demo.db")
	exported := filepath.Join(dir, "wardrobe.json")
	mine := filepath.Join(dir, "mine.db")

	steps := [][]string{
		{"demo", "--db", demo},
		{"export", "--db", demo, exported},
		{"import", "--db", mine, exported},
		{"config", "--db", mine, "set", "fit.date_format", "dmy"},
		{"config", "--db", mine, "set", "fit.labels", `{"wearable":"Tracker"}`},
		{"config", "--db", mine, "unset", "instructions"},
	}
	for _, args := range steps {
		if err := run(args); err != nil {
			t.Fatalf("valet %s: %v", strings.Join(args, " "), err)
		}
	}

	if err := run([]string{"demo", "--db", demo}); err == nil {
		t.Error("demo should refuse to overwrite an existing file without --force")
	}
	if err := run([]string{"demo", "--db", demo, "--force"}); err != nil {
		t.Errorf("demo --force: %v", err)
	}
	if err := run([]string{"import", "--db", mine, exported}); err == nil {
		t.Error("import into a populated database should be refused")
	}
}

func TestConfigRejectsBadValuesWhenSet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "valet.db")
	for _, args := range [][]string{
		{"config", "--db", path, "set", "fit.date_format", "yyyy-mm-dd"},
		{"config", "--db", path, "set", "fit.labels", `{"hat":"Cap"}`},
		{"config", "--db", path, "set", "fit.labels", `not json`},
		{"config", "--db", path, "set", "no.such.key", "x"},
	} {
		if err := run(args); err == nil {
			t.Errorf("valet %s: accepted, want an error", strings.Join(args, " "))
		}
	}
}

func TestUnknownCommandIsAnError(t *testing.T) {
	if err := run([]string{"serve-please"}); err == nil {
		t.Error("an unknown command should not silently start the server")
	}
}

func TestDefaultDatabaseIsInTheUserConfigFolder(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))

	if err := run([]string{"config", "set", "fit.date_format", "dmy"}); err != nil {
		t.Fatal(err)
	}
	if got, want := defaultDB(), filepath.Join(dir, "config", "valet", "valet.db"); got != want {
		t.Errorf("defaultDB() = %s, want %s", got, want)
	}
	if _, err := os.Stat(defaultDB()); err != nil {
		t.Errorf("database was not created in the config folder: %v", err)
	}
}
