package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JackIABishop/valet-mcp/internal/db"
)

// The tool must pass add_another and outfit_id through, and report what it did
// so a correction that hit the wrong outfit shows up straight away.
func TestLogOutfitToolAddsAndCorrectsByID(t *testing.T) {
	conn, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Exec(`INSERT INTO items (id, name, category) VALUES
		(1, 'Grey half-zip', 'top'), (2, 'Navy raincoat', 'outerwear'), (3, 'Black jeans', 'bottom')`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	tool := logOutfitTool(conn)
	call := func(args string) map[string]any {
		t.Helper()
		out, err := tool.Handle(context.Background(), json.RawMessage(args))
		if err != nil {
			t.Fatalf("log_outfit %s: %v", args, err)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(out), &m); err != nil {
			t.Fatalf("decode %q: %v", out, err)
		}
		return m
	}

	office := call(`{"worn_on":"2026-12-16","title":"Office","items":[{"item_id":3,"role":"trousers"}]}`)
	dinner := call(`{"worn_on":"2026-12-16","title":"Off the Clock","add_another":true,"items":[
		{"item_id":1,"role":"layer"},{"item_id":2,"role":"layer"},{"item_id":3,"role":"trousers"}]}`)

	if dinner["action"] != "created" || dinner["outfit_id"] == office["outfit_id"] {
		t.Fatalf("dinner = %v, want a new outfit", dinner)
	}
	if others, _ := dinner["other_outfits_today"].([]any); len(others) != 1 || others[0] != office["outfit_id"] {
		t.Errorf("other_outfits_today = %v, want [%v]", dinner["other_outfits_today"], office["outfit_id"])
	}
	// Both layers render, knit before raincoat, as given.
	md, _ := dinner["markdown"].(string)
	if i, j := strings.Index(md, "Grey half-zip"), strings.Index(md, "Navy raincoat"); i < 0 || j < i {
		t.Errorf("markdown layers wrong:\n%s", md)
	}

	fixed := call(`{"worn_on":"2026-12-16","outfit_id":` + jsonNum(office["outfit_id"]) + `,"title":"Office","items":[{"item_id":3,"role":"trousers"},{"item_id":2,"role":"layer"}]}`)
	if fixed["action"] != "corrected" || fixed["outfit_id"] != office["outfit_id"] {
		t.Errorf("correction = %v, want office corrected in place", fixed)
	}

	var n int
	conn.QueryRow(`SELECT count(*) FROM outfits WHERE worn_on = '2026-12-16'`).Scan(&n)
	if n != 2 {
		t.Errorf("got %d outfits, want 2", n)
	}
}

func jsonNum(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
