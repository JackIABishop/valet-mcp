package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestDemoPopulatesOnlyAnEmptyDatabase(t *testing.T) {
	conn, err := Open(filepath.Join(t.TempDir(), "demo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := context.Background()
	if err := LoadDemo(ctx, conn); err != nil {
		t.Fatal(err)
	}
	var items, briefs int
	if err := conn.QueryRow("SELECT count(*) FROM items").Scan(&items); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow("SELECT count(*) FROM style_brief_sections").Scan(&briefs); err != nil {
		t.Fatal(err)
	}
	if items != 3 || briefs != 1 {
		t.Fatalf("items=%d briefs=%d", items, briefs)
	}
	if err := LoadDemo(ctx, conn); err == nil {
		t.Fatal("second demo load must refuse")
	}
	var after int
	if err := conn.QueryRow("SELECT count(*) FROM items").Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != items {
		t.Fatal("refused demo changed items")
	}
}

func TestDemoRefusesExistingPreferencesWithoutItems(t *testing.T) {
	conn, err := Open(filepath.Join(t.TempDir(), "personal.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _, err = UpdateStyleBrief(context.Background(), conn, "preferences", "Preferences", "Keep these rules.", "User supplied")
	if err != nil {
		t.Fatal(err)
	}
	if err := LoadDemo(context.Background(), conn); err == nil {
		t.Fatal("existing preferences must be protected")
	}
	brief, err := StyleBrief(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	if brief == "" {
		t.Fatal("preferences disappeared")
	}
}
