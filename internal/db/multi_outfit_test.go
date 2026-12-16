package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func countOutfitsOn(t *testing.T, conn *sql.DB, date string) int {
	t.Helper()
	var n int
	if err := conn.QueryRow(`SELECT count(*) FROM outfits WHERE worn_on = ?`, date).Scan(&n); err != nil {
		t.Fatalf("count outfits on %s: %v", date, err)
	}
	return n
}

func itemNamesOf(t *testing.T, conn *sql.DB, outfitID int64) []string {
	t.Helper()
	items, err := outfitItems(context.Background(), conn, outfitID)
	if err != nil {
		t.Fatalf("items of outfit %d: %v", outfitID, err)
	}
	var names []string
	for _, it := range items {
		names = append(names, it.Name)
	}
	return names
}

func officeAndEvening(t *testing.T, conn *sql.DB, date string) (office, evening int64) {
	t.Helper()
	ctx := context.Background()
	var err error
	office, _, err = LogOutfit(ctx, conn, OutfitInput{
		WornOn: date, Title: "Office", Occasion: "office",
		Items: []OutfitItem{
			{Name: "Black tailored trousers", Role: "trousers"},
			{Name: "Brown leather belt", Role: "belt"},
		},
	})
	if err != nil {
		t.Fatalf("log office outfit: %v", err)
	}
	evening, _, err = LogOutfit(ctx, conn, OutfitInput{
		WornOn: date, Title: "Evening", AddAnother: true,
		Items: []OutfitItem{
			{Name: "Black hoodie", Role: "top"},
			{Name: "Black jeans", Role: "trousers"},
			{Name: "Brown leather belt", Role: "belt"},
		},
	})
	if err != nil {
		t.Fatalf("log evening outfit: %v", err)
	}
	return office, evening
}

// An evening fit after the office fit is a second outfit, not a correction of
// the first.
func TestAddAnotherKeepsTheDaysExistingOutfit(t *testing.T) {
	conn := testDB(t)
	office, evening := officeAndEvening(t, conn, "2026-12-16")

	if office == evening {
		t.Fatalf("both outfits got id %d", office)
	}
	if n := countOutfitsOn(t, conn, "2026-12-16"); n != 2 {
		t.Fatalf("got %d outfits on the date, want 2", n)
	}
	if got := itemNamesOf(t, conn, office); len(got) != 2 {
		t.Errorf("office outfit items = %v, want its two pieces untouched", got)
	}

	history, err := ListOutfits(context.Background(), conn, "2026-12-16", "2026-12-16", "", 0)
	if err != nil {
		t.Fatalf("ListOutfits: %v", err)
	}
	if len(history) != 2 || history[0].ID != evening || history[1].ID != office {
		t.Errorf("history order = %+v, want evening then office", history)
	}
}

// Correcting one outfit by id must leave the other outfit that day alone, and
// keep the corrected outfit's id so links to it still work.
func TestOutfitIDCorrectsOnlyThatOutfit(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)
	office, evening := officeAndEvening(t, conn, "2026-12-16")

	res, _, err := LogOutfitFrom(ctx, conn, OutfitInput{
		WornOn: "2026-12-16", Title: "Evening, revised", OutfitID: evening,
		Items: []OutfitItem{
			{Name: "Black hoodie", Role: "top"},
			{Name: "Black tailored trousers", Role: "trousers"},
		},
	}, "test")
	if err != nil {
		t.Fatalf("correct evening outfit: %v", err)
	}
	if res.OutfitID != evening || res.Action != "update" {
		t.Errorf("result = %+v, want update of %d", res, evening)
	}
	if len(res.SameDay) != 1 || res.SameDay[0] != office {
		t.Errorf("SameDay = %v, want [%d]", res.SameDay, office)
	}
	if n := countOutfitsOn(t, conn, "2026-12-16"); n != 2 {
		t.Fatalf("got %d outfits on the date, want 2", n)
	}
	if got := strings.Join(itemNamesOf(t, conn, office), ","); got != "Black tailored trousers,Brown leather belt" {
		t.Errorf("office outfit changed: %s", got)
	}
	if got := strings.Join(itemNamesOf(t, conn, evening), ","); got != "Black hoodie,Black tailored trousers" {
		t.Errorf("evening outfit = %s, want the corrected pieces", got)
	}

	// Jeans came out of the only outfit they were in.
	var jeans int
	conn.QueryRow(`SELECT wear_count FROM item_availability WHERE name = 'Black jeans'`).Scan(&jeans)
	if jeans != 0 {
		t.Errorf("Black jeans wear_count = %d, want 0 after the correction", jeans)
	}
}

// With two outfits on a day, a plain re-log cannot know which one is meant, so
// it must refuse rather than overwrite either.
func TestPlainRelogOfAMultiOutfitDayIsRefused(t *testing.T) {
	conn := testDB(t)
	officeAndEvening(t, conn, "2026-12-16")

	_, _, err := LogOutfit(context.Background(), conn, OutfitInput{
		WornOn: "2026-12-16",
		Items:  []OutfitItem{{Name: "Black jeans", Role: "trousers"}},
	})
	if err == nil || !strings.Contains(err.Error(), "outfit_id") {
		t.Fatalf("err = %v, want a refusal naming outfit_id", err)
	}
	if n := countOutfitsOn(t, conn, "2026-12-16"); n != 2 {
		t.Errorf("got %d outfits after the refused call, want 2", n)
	}
}

func TestOutfitIDMisuseIsRejected(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)
	office, _ := officeAndEvening(t, conn, "2026-12-16")
	items := []OutfitItem{{Name: "Black jeans", Role: "trousers"}}

	for _, tc := range []struct {
		name string
		in   OutfitInput
		want string
	}{
		{"both modes", OutfitInput{WornOn: "2026-12-16", OutfitID: office, AddAnother: true, Items: items}, "not both"},
		{"unknown id", OutfitInput{WornOn: "2026-12-16", OutfitID: 9999, Items: items}, "no logged outfit"},
		{"wrong date", OutfitInput{WornOn: "2026-12-17", OutfitID: office, Items: items}, "logged for 2026-12-16"},
	} {
		if _, _, err := LogOutfit(ctx, conn, tc.in); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", tc.name, err, tc.want)
		}
	}
	if got := itemNamesOf(t, conn, office); len(got) != 2 {
		t.Errorf("office outfit changed by a rejected call: %v", got)
	}
}

// A piece in both of a day's outfits was worn once that day. Counting it twice
// would make the belt, the watch and the raincoat look twice as used.
func TestAPieceInTwoOutfitsOnOneDayIsOneWear(t *testing.T) {
	conn := testDB(t)
	officeAndEvening(t, conn, today())

	var wears, onCooldown int
	if err := conn.QueryRow(
		`SELECT wear_count FROM item_availability WHERE name = 'Brown leather belt'`).Scan(&wears); err != nil {
		t.Fatalf("read wear count: %v", err)
	}
	if wears != 1 {
		t.Errorf("belt wear_count = %d, want 1", wears)
	}
	if err := conn.QueryRow(
		`SELECT on_cooldown FROM item_availability WHERE name = 'Black jeans'`).Scan(&onCooldown); err != nil {
		t.Fatalf("read cooldown: %v", err)
	}
	if onCooldown != 1 {
		t.Error("jeans from the evening outfit should be on cooldown")
	}
}

// A database made before multi-outfit days has a unique index on worn_on and
// counts wear per outfit. Opening it must convert both without losing a row.
func TestOpenMigratesAnOldOneOutfitPerDayDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(schemaSQL); err != nil {
		t.Fatalf("build legacy schema: %v", err)
	}
	if _, err := legacy.Exec(`
		INSERT INTO category_defaults (category, cooldown_days, stale_days) VALUES ('bottom', 3, 60);
		INSERT INTO items (id, name, category) VALUES (1, 'Navy suit', 'bottom');
		INSERT INTO outfits (id, worn_on, title) VALUES (7, '2026-12-16', 'Office');
		INSERT INTO outfit_items (outfit_id, item_id, role) VALUES (7, 1, 'layer'), (7, 1, 'trousers');`); err != nil {
		t.Fatalf("seed legacy rows: %v", err)
	}
	legacy.Close()

	conn, err := Open(path)
	if err != nil {
		t.Fatalf("open legacy database: %v", err)
	}
	defer conn.Close()

	var unique int
	if err := conn.QueryRow(
		`SELECT "unique" FROM pragma_index_list('outfits') WHERE name = 'idx_outfits_worn_on'`).Scan(&unique); err != nil {
		t.Fatalf("read index: %v", err)
	}
	if unique != 0 {
		t.Error("worn_on index is still unique after migration")
	}
	if got := itemNamesOf(t, conn, 7); len(got) != 2 {
		t.Errorf("outfit 7 items = %v, want both rows to survive the migration", got)
	}
	// A suit in two roles of one outfit was one wear, not two.
	var wears int
	if err := conn.QueryRow(`SELECT wear_count FROM item_availability WHERE item_id = 1`).Scan(&wears); err != nil {
		t.Fatalf("read wear count: %v", err)
	}
	if wears != 1 {
		t.Errorf("wear_count = %d, want 1", wears)
	}

	if _, _, err := LogOutfit(context.Background(), conn, OutfitInput{
		WornOn: "2026-12-16", AddAnother: true,
		Items: []OutfitItem{{ItemID: 1, Role: "trousers"}},
	}); err != nil {
		t.Fatalf("add a second outfit after migration: %v", err)
	}
	if n := countOutfitsOn(t, conn, "2026-12-16"); n != 2 {
		t.Errorf("got %d outfits, want 2", n)
	}
}
