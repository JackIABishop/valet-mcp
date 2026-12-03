package db

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

func seasonalDB(t *testing.T) *sql.DB {
	t.Helper()
	conn := testDB(t)

	seasonal := []struct {
		name, category, season, location string
	}{
		{"Caramel wool overcoat", "outerwear", "winter", "wardrobe"},
		{"Brown leather gloves", "glove", "winter", "wardrobe"},
		{"Sand shorts", "shorts", "summer", "wardrobe"},
		{"Linen shirt", "top", "summer", "wardrobe"},
		{"Navy shorts", "shorts", "summer", "storage"},
		{"Grey quarter zip", "top", "all-season", "wardrobe"},
		{"Belstaff jacket", "outerwear", "transitional", "wardrobe"},
	}
	for _, s := range seasonal {
		if _, err := conn.Exec(
			`INSERT INTO items (name, category, season, location) VALUES (?, ?, ?, ?)`,
			s.name, s.category, s.season, s.location); err != nil {
			t.Fatalf("seed %q: %v", s.name, err)
		}
	}
	return conn
}

// The changeover moves the season that is ending out and the one starting in.
// All-season and transitional pieces stay put — they are why the wardrobe works
// year round, and shuffling them would be busywork.
func TestPlanChangeoverMovesOnlyTheSeasonalExtremes(t *testing.T) {
	ctx := context.Background()
	conn := seasonalDB(t)

	plan, err := PlanChangeover(ctx, conn, "winter")
	if err != nil {
		t.Fatalf("PlanChangeover: %v", err)
	}

	toStorage := names(plan.ToStorage)
	if len(toStorage) != 2 {
		t.Errorf("to_storage = %v, want the two summer pieces in the wardrobe", toStorage)
	}
	for _, stays := range []string{"Grey quarter zip", "Belstaff jacket", "Caramel wool overcoat"} {
		if contains(toStorage, stays) {
			t.Errorf("%q should not be moved to storage for winter", stays)
		}
	}

	// Nothing winter-ish is in storage, so nothing comes out.
	if len(plan.ToWardrobe) != 0 {
		t.Errorf("to_wardrobe = %v, want nothing", names(plan.ToWardrobe))
	}
}

func TestPlanChangeoverBringsTheStartingSeasonOutOfStorage(t *testing.T) {
	ctx := context.Background()
	conn := seasonalDB(t)

	plan, err := PlanChangeover(ctx, conn, "summer")
	if err != nil {
		t.Fatalf("PlanChangeover: %v", err)
	}

	if got := names(plan.ToWardrobe); len(got) != 1 || got[0] != "Navy shorts" {
		t.Errorf("to_wardrobe = %v, want the summer piece sitting in storage", got)
	}
	if got := names(plan.ToStorage); len(got) != 2 {
		t.Errorf("to_storage = %v, want the two winter pieces", got)
	}
}

// The plan is only as good as the season column, and after the initial import
// most of it was a placeholder. Saying so in the result is the difference
// between a useful plan and a confident wrong one.
func TestPlanChangeoverReportsHowMuchSeasonDataIsMissing(t *testing.T) {
	ctx := context.Background()
	conn := seasonalDB(t)

	plan, err := PlanChangeover(ctx, conn, "winter")
	if err != nil {
		t.Fatalf("PlanChangeover: %v", err)
	}
	if plan.Unclassified == 0 {
		t.Error("items_with_no_stated_season = 0, but the seed has all-season and unset items")
	}
}

func TestPlanChangeoverRejectsANonSeason(t *testing.T) {
	ctx := context.Background()
	conn := seasonalDB(t)

	if _, err := PlanChangeover(ctx, conn, "autumn"); err == nil ||
		!strings.Contains(err.Error(), "summer, winter or transitional") {
		t.Errorf("err = %v, want the valid seasons listed", err)
	}
}

// Knowing when something was put away is the whole point of the column.
func TestMovingAnItemStampsTheDate(t *testing.T) {
	ctx := context.Background()
	conn := seasonalDB(t)

	id := itemID(t, conn, "Sand shorts")
	storage := "storage"
	if _, err := UpdateItems(ctx, conn, []int64{id}, ItemUpdate{Location: &storage}); err != nil {
		t.Fatalf("UpdateItems: %v", err)
	}

	var stamped sql.NullString
	if err := conn.QueryRow(
		`SELECT location_changed_at FROM items WHERE id = ?`, id).Scan(&stamped); err != nil {
		t.Fatalf("read stamp: %v", err)
	}
	if !stamped.Valid || stamped.String == "" {
		t.Error("location_changed_at was not set when the item moved")
	}
}

// A change that is not a move must not touch the move date.
func TestAnUnrelatedEditLeavesTheMoveDateAlone(t *testing.T) {
	ctx := context.Background()
	conn := seasonalDB(t)

	id := itemID(t, conn, "Sand shorts")
	size := "34"
	if _, err := UpdateItems(ctx, conn, []int64{id}, ItemUpdate{Size: &size}); err != nil {
		t.Fatalf("UpdateItems: %v", err)
	}

	var stamped sql.NullString
	if err := conn.QueryRow(
		`SELECT location_changed_at FROM items WHERE id = ?`, id).Scan(&stamped); err != nil {
		t.Fatalf("read stamp: %v", err)
	}
	if stamped.Valid {
		t.Error("location_changed_at was set by an edit that did not move the item")
	}
}

func names(items []Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Name)
	}
	return out
}

func contains(haystack []string, needle string) bool {
	for _, h := range haystack {
		if h == needle {
			return true
		}
	}
	return false
}

// A fragrance or a watch can be seasonal in use without ever being boxed up.
// Proposing to store one is noise in a plan that is otherwise actionable.
func TestChangeoverOnlyProposesThingsYouWouldActuallyBoxUp(t *testing.T) {
	ctx := context.Background()
	conn := seasonalDB(t)

	unstorable := []struct{ name, category string }{
		{"Tom Ford Neroli Portofino", "fragrance"},
		{"Omega Aqua Terra", "watch"},
		{"Whoop SuperKnit Glacier", "whoop_band"},
		{"Garrett Leight Ruskin", "sunglasses"},
	}
	for _, u := range unstorable {
		if _, err := conn.Exec(
			`INSERT INTO items (name, category, season, location) VALUES (?, ?, 'summer', 'wardrobe')`,
			u.name, u.category); err != nil {
			t.Fatalf("seed %q: %v", u.name, err)
		}
	}

	plan, err := PlanChangeover(ctx, conn, "winter")
	if err != nil {
		t.Fatalf("PlanChangeover: %v", err)
	}

	for _, u := range unstorable {
		if contains(names(plan.ToStorage), u.name) {
			t.Errorf("%s (%s) was proposed for storage; it is never boxed up", u.name, u.category)
		}
	}
	// The actual garments still are.
	if !contains(names(plan.ToStorage), "Sand shorts") {
		t.Error("shorts should still be proposed for winter storage")
	}
}
