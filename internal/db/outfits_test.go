package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()

	conn, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { conn.Close() })

	seed := []struct{ name, category string }{
		{"Black cotton hoodie", "top"},
		{"Black jeans", "bottom"},
		{"Black tailored trousers", "bottom"},
		{"White ankle trainer socks", "sock"},
		{"Trail trainers", "footwear"},
		{"Brown leather belt", "belt"},
	}
	for _, s := range seed {
		if _, err := conn.Exec(
			`INSERT INTO items (name, category) VALUES (?, ?)`, s.name, s.category); err != nil {
			t.Fatalf("seed %q: %v", s.name, err)
		}
	}

	return conn
}

// today is used wherever a test asserts on cooldown. Cooldown is measured
// from now, so a hard-coded date makes the test pass only in the days around
// when it was written — these two started failing three weeks later.
func today() string {
	return time.Now().Format("2006-01-02")
}

func itemID(t *testing.T, conn *sql.DB, name string) int64 {
	t.Helper()
	var id int64
	if err := conn.QueryRow(`SELECT id FROM items WHERE name = ?`, name).Scan(&id); err != nil {
		t.Fatalf("look up %q: %v", name, err)
	}
	return id
}

// Re-confirming an amended fit must correct the record, not leave two versions
// of the same morning in the wear history.
func TestLogOutfitReplacesAnExistingEntryForTheSameDate(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	first := OutfitInput{
		WornOn:   "2026-09-04",
		Occasion: "office",
		Items: []OutfitItem{
			{Name: "Black cotton hoodie", Role: "top"},
			{Name: "Black jeans", Role: "trousers"},
		},
	}
	if _, _, err := LogOutfit(ctx, conn, first); err != nil {
		t.Fatalf("first LogOutfit: %v", err)
	}

	second := first
	second.Items = []OutfitItem{
		{Name: "Black cotton hoodie", Role: "top"},
		{Name: "Black tailored trousers", Role: "trousers"},
	}
	if _, _, err := LogOutfit(ctx, conn, second); err != nil {
		t.Fatalf("second LogOutfit: %v", err)
	}

	var outfits int
	if err := conn.QueryRow(`SELECT count(*) FROM outfits WHERE worn_on = '2026-09-04'`).Scan(&outfits); err != nil {
		t.Fatalf("count outfits: %v", err)
	}
	if outfits != 1 {
		t.Errorf("got %d outfits for the date, want 1", outfits)
	}

	// The swapped-out trousers must no longer count as worn.
	var jeansWears int
	if err := conn.QueryRow(
		`SELECT wear_count FROM item_availability WHERE name = 'Black jeans'`).Scan(&jeansWears); err != nil {
		t.Fatalf("read wear count: %v", err)
	}
	if jeansWears != 0 {
		t.Errorf("Black jeans wear_count = %d, want 0 — they were swapped out", jeansWears)
	}
}

// Cooldown is what stops a sock being recommended again while it is in the
// wash, so it has to follow from logging without any further step.
func TestLoggingAnOutfitPutsItemsOnTheirCategoryCooldown(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	_, _, err := LogOutfit(ctx, conn, OutfitInput{
		WornOn: today(),
		Items: []OutfitItem{
			{Name: "White ankle trainer socks", Role: "socks"},
			{Name: "Brown leather belt", Role: "belt"},
		},
	})
	if err != nil {
		t.Fatalf("LogOutfit: %v", err)
	}

	for _, tc := range []struct {
		name           string
		wantOnCooldown bool
		why            string
	}{
		{"White ankle trainer socks", true, "socks are in the wash for seven days"},
		{"Brown leather belt", false, "nothing stops the same belt two days running"},
	} {
		var onCooldown int
		if err := conn.QueryRow(
			`SELECT on_cooldown FROM item_availability WHERE name = ?`, tc.name).Scan(&onCooldown); err != nil {
			t.Fatalf("read cooldown for %q: %v", tc.name, err)
		}
		if got := onCooldown == 1; got != tc.wantOnCooldown {
			t.Errorf("%s: on_cooldown = %v, want %v — %s", tc.name, got, tc.wantOnCooldown, tc.why)
		}
	}
}

// An item silently dropped would corrupt the wear history this exists to
// record, so an unmatched or ambiguous name must fail the whole call.
func TestLogOutfitRejectsUnresolvableItems(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	tests := []struct {
		name     string
		item     OutfitItem
		wantText string
	}{
		{
			name:     "no such item",
			item:     OutfitItem{Name: "Tweed plus fours", Role: "trousers"},
			wantText: "no wardrobe item matches",
		},
		{
			name:     "ambiguous name lists the candidates",
			item:     OutfitItem{Name: "Black", Role: "trousers"},
			wantText: "matches several items",
		},
		{
			name:     "missing role",
			item:     OutfitItem{Name: "Black jeans"},
			wantText: "no role",
		},
		{
			name:     "no identifier at all",
			item:     OutfitItem{Role: "top"},
			wantText: "item_id or name",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := LogOutfit(ctx, conn, OutfitInput{
				WornOn: "2026-09-05",
				Items:  []OutfitItem{tc.item},
			})
			if err == nil {
				t.Fatal("expected an error, got none")
			}
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("error = %q, want it to mention %q", err, tc.wantText)
			}

			var outfits int
			if err := conn.QueryRow(`SELECT count(*) FROM outfits`).Scan(&outfits); err != nil {
				t.Fatalf("count outfits: %v", err)
			}
			if outfits != 0 {
				t.Errorf("a failed log left %d outfits behind; it must roll back", outfits)
			}
		})
	}
}

func TestLogOutfitPrefersItemIDOverName(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	id := itemID(t, conn, "Black tailored trousers")

	_, resolved, err := LogOutfit(ctx, conn, OutfitInput{
		WornOn: "2026-09-04",
		// "Black" alone would be ambiguous; the id settles it.
		Items: []OutfitItem{{ItemID: id, Name: "Black", Role: "trousers"}},
	})
	if err != nil {
		t.Fatalf("LogOutfit: %v", err)
	}
	if len(resolved) != 1 || resolved[0].Name != "Black tailored trousers" {
		t.Errorf("resolved = %+v, want the item named by id", resolved)
	}
}

func TestLogOutfitRequiresADateAndAtLeastOneItem(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	if _, _, err := LogOutfit(ctx, conn, OutfitInput{
		Items: []OutfitItem{{Name: "Black jeans", Role: "trousers"}},
	}); err == nil || !strings.Contains(err.Error(), "worn_on is required") {
		t.Errorf("missing date: err = %v, want a complaint about worn_on", err)
	}

	if _, _, err := LogOutfit(ctx, conn, OutfitInput{
		WornOn: "2026-09-04",
	}); err == nil || !strings.Contains(err.Error(), "at least one item") {
		t.Errorf("empty outfit: err = %v, want a complaint about items", err)
	}
}

func strPtr(s string) *string { return &s }

// The review pass means correcting the same field on dozens of items, so bulk
// is the normal case rather than a convenience.
func TestUpdateItemsAppliesToEveryListedItem(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	ids := []int64{
		itemID(t, conn, "Black jeans"),
		itemID(t, conn, "Black tailored trousers"),
	}

	changes, err := UpdateItems(ctx, conn, ids, ItemUpdate{
		Location:   strPtr("storage"),
		ColourTemp: strPtr("cool"),
	})
	if err != nil {
		t.Fatalf("UpdateItems: %v", err)
	}
	if len(changes) != 2 {
		t.Fatalf("changed %d items, want 2", len(changes))
	}

	var inStorage int
	if err := conn.QueryRow(
		`SELECT count(*) FROM items WHERE location = 'storage'`).Scan(&inStorage); err != nil {
		t.Fatalf("count storage: %v", err)
	}
	if inStorage != 2 {
		t.Errorf("%d items in storage, want 2", inStorage)
	}
}

// A field already holding the requested value is not a change, and recording it
// as one would make the change log useless for answering "what actually moved".
func TestUpdateItemsSkipsFieldsAlreadyAtTheRequestedValue(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	id := itemID(t, conn, "Black jeans")

	if _, err := UpdateItems(ctx, conn, []int64{id}, ItemUpdate{Colour: strPtr("black")}); err != nil {
		t.Fatalf("first update: %v", err)
	}

	changes, err := UpdateItems(ctx, conn, []int64{id}, ItemUpdate{Colour: strPtr("black")})
	if err != nil {
		t.Fatalf("second update: %v", err)
	}
	if len(changes) != 0 {
		t.Errorf("re-setting the same value reported changes: %+v", changes)
	}

	var logged int
	if err := conn.QueryRow(
		`SELECT count(*) FROM change_log WHERE entity_type='item' AND action='update'`).Scan(&logged); err != nil {
		t.Fatalf("count change log: %v", err)
	}
	if logged != 1 {
		t.Errorf("change_log has %d update rows, want 1 — a non-change must not be logged", logged)
	}
}

// The change log has to answer "what did it say before", so previous values are
// captured rather than just the new ones.
func TestUpdateItemsRecordsThePreviousValue(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	id := itemID(t, conn, "Black jeans")

	changes, err := UpdateItems(ctx, conn, []int64{id}, ItemUpdate{Status: strPtr("donated")})
	if err != nil {
		t.Fatalf("UpdateItems: %v", err)
	}

	got := changes[id]
	if len(got) != 1 || got[0].From != "active" || got[0].To != "donated" {
		t.Fatalf("changes = %+v, want status active -> donated", got)
	}

	var from, to string
	if err := conn.QueryRow(
		`SELECT old_value, new_value FROM change_log
		 WHERE entity_type='item' AND field='status'`).Scan(&from, &to); err != nil {
		t.Fatalf("read change log: %v", err)
	}
	if from != "active" || to != "donated" {
		t.Errorf("change_log recorded %q -> %q, want active -> donated", from, to)
	}
}

func TestUpdateItemsRefusesToClearRequiredFields(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	id := itemID(t, conn, "Black jeans")

	if _, err := UpdateItems(ctx, conn, []int64{id}, ItemUpdate{Name: strPtr("  ")}); err == nil ||
		!strings.Contains(err.Error(), "cannot be cleared") {
		t.Errorf("err = %v, want a refusal to clear the name", err)
	}
}

func TestUpdateItemsRejectsAnEmptyChange(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	if _, err := UpdateItems(ctx, conn, []int64{itemID(t, conn, "Black jeans")}, ItemUpdate{}); err == nil ||
		!strings.Contains(err.Error(), "nothing to change") {
		t.Errorf("err = %v, want a complaint that no fields were given", err)
	}
}

func TestAddItemRequiresNameAndCategory(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	if _, err := AddItem(ctx, conn, NewItem{Category: "top"}); err == nil ||
		!strings.Contains(err.Error(), "needs a name") {
		t.Errorf("err = %v, want a complaint about the name", err)
	}
	if _, err := AddItem(ctx, conn, NewItem{Name: "Something"}); err == nil ||
		!strings.Contains(err.Error(), "needs a category") {
		t.Errorf("err = %v, want a complaint about the category", err)
	}
}

// Defaults matter because the assistant will usually not supply them.
func TestAddItemDefaultsToActiveInTheWardrobe(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	id, err := AddItem(ctx, conn, NewItem{Name: "Navy padded vest", Category: "outerwear"})
	if err != nil {
		t.Fatalf("AddItem: %v", err)
	}

	var status, location string
	if err := conn.QueryRow(
		`SELECT status, location FROM items WHERE id = ?`, id).Scan(&status, &location); err != nil {
		t.Fatalf("read new item: %v", err)
	}
	if status != "active" || location != "wardrobe" {
		t.Errorf("status/location = %q/%q, want active/wardrobe", status, location)
	}
}

// Cooldown means physically unavailable, not "shouldn't repeat". A watch that
// complements the fit should be wearable however recently it was last on;
// varying it is a style judgement made from last_worn, not a hard block.
func TestCooldownOnlyAppliesToItemsThatAreActuallyUnavailable(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	if _, err := conn.Exec(
		`INSERT INTO items (name, category) VALUES ('Steel sports watch', 'watch')`); err != nil {
		t.Fatalf("seed watch: %v", err)
	}

	if _, _, err := LogOutfit(ctx, conn, OutfitInput{
		WornOn: today(),
		Items: []OutfitItem{
			{Name: "White ankle trainer socks", Role: "socks"},
			{Name: "Steel sports watch", Role: "watch"},
		},
	}); err != nil {
		t.Fatalf("LogOutfit: %v", err)
	}

	for _, tc := range []struct {
		name string
		want bool
		why  string
	}{
		{"White ankle trainer socks", true, "in the wash"},
		{"Steel sports watch", false, "a watch is never unavailable"},
	} {
		var onCooldown int
		if err := conn.QueryRow(
			`SELECT on_cooldown FROM item_availability WHERE name = ?`, tc.name).Scan(&onCooldown); err != nil {
			t.Fatalf("read cooldown for %q: %v", tc.name, err)
		}
		if got := onCooldown == 1; got != tc.want {
			t.Errorf("%s: on_cooldown = %v, want %v — %s", tc.name, got, tc.want, tc.why)
		}
	}
}

// Before any history exists every item is unworn. Reporting the whole wardrobe
// as "gone stale" on day one buries the real answer once history builds up.
func TestNeverWornIsDistinctFromStale(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	var stale, never int
	if err := conn.QueryRow(
		`SELECT sum(is_stale), sum(never_worn) FROM item_availability`).Scan(&stale, &never); err != nil {
		t.Fatalf("read availability: %v", err)
	}
	if stale != 0 {
		t.Errorf("%d items stale on a fresh database, want 0", stale)
	}
	if never == 0 {
		t.Error("never_worn = 0 on a fresh database, want every item")
	}

	if _, _, err := LogOutfit(ctx, conn, OutfitInput{
		WornOn: "2026-09-04",
		Items:  []OutfitItem{{Name: "Black jeans", Role: "trousers"}},
	}); err != nil {
		t.Fatalf("LogOutfit: %v", err)
	}

	var neverWorn int
	if err := conn.QueryRow(
		`SELECT never_worn FROM item_availability WHERE name = 'Black jeans'`).Scan(&neverWorn); err != nil {
		t.Fatalf("read never_worn: %v", err)
	}
	if neverWorn != 0 {
		t.Error("an item that has been logged is no longer never_worn")
	}
}

// A fit logged for a future date makes the elapsed time negative, and
// "negative < cooldown" is true for any cooldown including zero. Without a
// guard, logging tomorrow's outfit blocks every watch, belt and fragrance in
// it — the exact thing zero cooldown exists to prevent.
func TestFutureDatedOutfitDoesNotBlockZeroCooldownItems(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	if _, err := conn.Exec(
		`INSERT INTO items (name, category) VALUES ('Steel sports watch', 'watch')`); err != nil {
		t.Fatalf("seed watch: %v", err)
	}

	tomorrow := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	if _, _, err := LogOutfit(ctx, conn, OutfitInput{
		WornOn: tomorrow,
		Items: []OutfitItem{
			{Name: "Steel sports watch", Role: "watch"},
			{Name: "Brown leather belt", Role: "belt"},
			{Name: "White ankle trainer socks", Role: "socks"},
		},
	}); err != nil {
		t.Fatalf("LogOutfit: %v", err)
	}

	for _, tc := range []struct {
		name string
		want bool
		why  string
	}{
		{"Steel sports watch", false, "zero cooldown means never unavailable"},
		{"Brown leather belt", false, "zero cooldown means never unavailable"},
		{"White ankle trainer socks", true, "seven day cooldown still applies"},
	} {
		var onCooldown int
		if err := conn.QueryRow(
			`SELECT on_cooldown FROM item_availability WHERE name = ?`, tc.name).Scan(&onCooldown); err != nil {
			t.Fatalf("read cooldown for %q: %v", tc.name, err)
		}
		if got := onCooldown == 1; got != tc.want {
			t.Errorf("%s: on_cooldown = %v, want %v — %s", tc.name, got, tc.want, tc.why)
		}
	}
}
