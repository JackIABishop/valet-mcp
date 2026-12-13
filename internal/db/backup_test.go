package db

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupAndRestorePreserveWearHistory(t *testing.T) {
	ctx := context.Background()
	source := testDB(t)
	if _, _, err := LogOutfit(ctx, source, OutfitInput{
		WornOn: "2026-09-04",
		Items:  []OutfitItem{{Name: "Black jeans", Role: "trousers"}},
	}); err != nil {
		t.Fatalf("seed outfit: %v", err)
	}

	dir := t.TempDir()
	backup := filepath.Join(dir, "off-machine", "valet-20260904.db")
	if err := BackupFile(ctx, source, backup); err != nil {
		t.Fatalf("BackupFile: %v", err)
	}
	if err := CheckIntegrity(ctx, backup); err != nil {
		t.Fatalf("backup integrity: %v", err)
	}

	restored := filepath.Join(dir, "restored.db")
	if err := RestoreFile(ctx, backup, restored, false); err != nil {
		t.Fatalf("RestoreFile: %v", err)
	}
	conn, err := Open(restored)
	if err != nil {
		t.Fatalf("open restored database: %v", err)
	}
	defer conn.Close()

	var wornOn, itemName string
	if err := conn.QueryRow(`
		SELECT o.worn_on, i.name
		FROM outfits o
		JOIN outfit_items oi ON oi.outfit_id=o.id
		JOIN items i ON i.id=oi.item_id`).Scan(&wornOn, &itemName); err != nil {
		t.Fatalf("read restored history: %v", err)
	}
	if wornOn != "2026-09-04" || itemName != "Black jeans" {
		t.Errorf("restored history = %q / %q", wornOn, itemName)
	}
}

func TestRestoreRefusesToOverwriteWithoutForce(t *testing.T) {
	ctx := context.Background()
	source := testDB(t)
	dir := t.TempDir()
	backup := filepath.Join(dir, "backup.db")
	if err := BackupFile(ctx, source, backup); err != nil {
		t.Fatalf("BackupFile: %v", err)
	}
	destination := filepath.Join(dir, "existing.db")
	if err := os.WriteFile(destination, []byte("keep me"), 0o600); err != nil {
		t.Fatalf("seed destination: %v", err)
	}

	err := RestoreFile(ctx, backup, destination, false)
	if err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("RestoreFile error = %v, want explicit overwrite refusal", err)
	}
	got, err := os.ReadFile(destination)
	if err != nil || string(got) != "keep me" {
		t.Fatalf("destination changed after refused restore: %q, %v", got, err)
	}
}
