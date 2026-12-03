package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JackIABishop/valet-mcp/internal/db"
)

// A third-party AI client can use wardrobe facts without a task-manager schema.
func TestLogOutfitReturnsWardrobeDataAndReadableSummary(t *testing.T) {
	conn, err := db.Open(filepath.Join(t.TempDir(), "wardrobe.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := context.Background()
	if err := db.LoadDemo(ctx, conn); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := conn.QueryRow("SELECT id FROM items WHERE category='top'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{"worn_on": "2027-01-02", "title": "Everyday", "items": []map[string]any{{"item_id": id, "role": "top"}}})
	reply, err := logOutfitTool(conn).Handle(ctx, args)
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(reply), &data); err != nil {
		t.Fatal(err)
	}
	if data["worn_on"] != "2027-01-02" || data["outfit_id"] == nil {
		t.Fatalf("missing wardrobe identity/date: %v", data)
	}
	items, ok := data["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("missing resolved items: %v", data)
	}
	item := items[0].(map[string]any)
	if item["name"] != "Example white shirt" {
		t.Fatalf("wrong resolved garment: %v", item)
	}
	markdown, ok := data["markdown"].(string)
	if !ok || !strings.Contains(markdown, "Example white shirt") {
		t.Fatal("missing readable outfit")
	}
	if _, exists := data["things"]; exists || strings.Contains(markdown, "When:") {
		t.Fatal("response depends on an external task manager")
	}
}
