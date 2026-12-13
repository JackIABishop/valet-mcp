package portable

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JackIABishop/valet-mcp/examples"
	"github.com/JackIABishop/valet-mcp/internal/db"
)

func open(t *testing.T) *sql.DB {
	t.Helper()
	conn, err := db.Open(filepath.Join(t.TempDir(), "valet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func demo(t *testing.T) Document {
	t.Helper()
	doc, err := Read(bytes.NewReader(examples.DemoWardrobe))
	if err != nil {
		t.Fatalf("the demo wardrobe must always parse: %v", err)
	}
	return doc
}

func TestDemoWardrobeImports(t *testing.T) {
	conn := open(t)
	doc := demo(t)
	if err := Import(context.Background(), conn, doc); err != nil {
		t.Fatalf("import demo: %v", err)
	}

	items, err := db.ListItems(context.Background(), conn, db.ItemFilter{IncludeAllStatuses: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != len(doc.Items) {
		t.Errorf("items = %d, want %d", len(items), len(doc.Items))
	}
	brief, err := db.StyleBrief(context.Background(), conn)
	if err != nil || !strings.Contains(brief, "## Palette") {
		t.Errorf("style brief not loaded: %v", err)
	}
}

// Export then import into a fresh database must give back the same document.
// This is what makes export a backup rather than a report.
func TestExportRoundTrips(t *testing.T) {
	ctx := context.Background()
	first := open(t)
	if err := Import(ctx, first, demo(t)); err != nil {
		t.Fatal(err)
	}
	exported, err := Export(ctx, first)
	if err != nil {
		t.Fatal(err)
	}

	second := open(t)
	if err := Import(ctx, second, exported); err != nil {
		t.Fatalf("re-import export: %v", err)
	}
	again, err := Export(ctx, second)
	if err != nil {
		t.Fatal(err)
	}

	var a, b bytes.Buffer
	Write(&a, exported)
	Write(&b, again)
	if a.String() != b.String() {
		t.Error("export → import → export changed the document")
	}
}

func TestImportRefusesANonEmptyDatabase(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	if _, err := db.AddItem(ctx, conn, db.NewItem{Name: "Existing tee", Category: "top"}); err != nil {
		t.Fatal(err)
	}
	err := Import(ctx, conn, demo(t))
	if err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Fatalf("err = %v, want a refusal to merge", err)
	}
}

// A bad line late in the document must leave nothing behind: half a wardrobe
// is worse than none.
func TestImportIsAllOrNothing(t *testing.T) {
	ctx := context.Background()
	conn := open(t)
	doc := demo(t)
	doc.Outfits[len(doc.Outfits)-1].Pieces[0].Item = "no-such-item"

	err := Import(ctx, conn, doc)
	if err == nil || !strings.Contains(err.Error(), "no-such-item") {
		t.Fatalf("err = %v, want it to name the bad ref", err)
	}
	var n int
	conn.QueryRow(`SELECT count(*) FROM items`).Scan(&n)
	if n != 0 {
		t.Errorf("%d items left behind by a failed import", n)
	}
}

func TestReadRejectsUnknownFieldsAndVersions(t *testing.T) {
	if _, err := Read(strings.NewReader(`{"valet": 1, "itemz": []}`)); err == nil {
		t.Error("a misspelt field should fail loudly, not import nothing")
	}
	if _, err := Read(strings.NewReader(`{"valet": 2, "items": []}`)); err == nil {
		t.Error("a newer format version should be refused")
	}
}

func TestShiftOutfitsMovesTheNewestToTheGivenDay(t *testing.T) {
	doc := Document{Outfits: []Outfit{{WornOn: "2026-01-01"}, {WornOn: "2026-01-10"}}}
	if err := doc.ShiftOutfits(time.Date(2026, 3, 1, 15, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if doc.Outfits[1].WornOn != "2026-03-01" || doc.Outfits[0].WornOn != "2026-02-20" {
		t.Errorf("dates = %s, %s; want 2026-02-20, 2026-03-01", doc.Outfits[0].WornOn, doc.Outfits[1].WornOn)
	}
}
