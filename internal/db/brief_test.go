package db

import (
	"context"
	"strings"
	"testing"
)

// Superseding rather than appending is the structural fix for rules that
// contradict each other, the failure mode of a styling notes document.
func TestUpdateStyleBriefSupersedesRatherThanAccumulates(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	if _, err := conn.Exec(
		`INSERT INTO style_brief_sections (slug, title, position) VALUES ('sunglasses', 'Sunglasses', 10)`); err != nil {
		t.Fatalf("seed section: %v", err)
	}
	if _, err := conn.Exec(
		`INSERT INTO style_brief_versions (section_id, body_md, note)
		 SELECT id, 'Only when the weather warrants it.', 'original'
		 FROM style_brief_sections WHERE slug = 'sunglasses'`); err != nil {
		t.Fatalf("seed version: %v", err)
	}

	if _, _, err := UpdateStyleBrief(ctx, conn, "sunglasses", "",
		"Default to including them.", "The owner gets caught out without them."); err != nil {
		t.Fatalf("UpdateStyleBrief: %v", err)
	}

	brief, err := StyleBrief(ctx, conn)
	if err != nil {
		t.Fatalf("StyleBrief: %v", err)
	}
	if !strings.Contains(brief, "Default to including them.") {
		t.Error("the new rule is not being served")
	}
	if strings.Contains(brief, "Only when the weather warrants it.") {
		t.Error("the superseded rule is still being served — both are in play again")
	}

	// The old text stays on record even though it is no longer served.
	var versions int
	if err := conn.QueryRow(`SELECT count(*) FROM style_brief_versions`).Scan(&versions); err != nil {
		t.Fatalf("count versions: %v", err)
	}
	if versions != 2 {
		t.Errorf("got %d versions, want 2 — history must be kept", versions)
	}
}

// The brief has to name its own sections, or a correction cannot be aimed.
func TestStyleBriefNamesItsSections(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	if _, err := conn.Exec(
		`INSERT INTO style_brief_sections (slug, title, position) VALUES ('weather', 'Weather Rules', 10)`); err != nil {
		t.Fatalf("seed section: %v", err)
	}
	if _, err := conn.Exec(
		`INSERT INTO style_brief_versions (section_id, body_md, note)
		 SELECT id, 'Check the morning low.', 'seed' FROM style_brief_sections WHERE slug = 'weather'`); err != nil {
		t.Fatalf("seed version: %v", err)
	}

	brief, err := StyleBrief(ctx, conn)
	if err != nil {
		t.Fatalf("StyleBrief: %v", err)
	}
	if !strings.Contains(brief, "`weather`") {
		t.Errorf("the section slug is missing from the brief:\n%s", brief)
	}
}

func TestUpdateStyleBriefRequiresANote(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	_, _, err := UpdateStyleBrief(ctx, conn, "weather", "Weather", "Some text.", "  ")
	if err == nil || !strings.Contains(err.Error(), "note explaining why") {
		t.Errorf("err = %v, want a demand for the reason the rule changed", err)
	}
}

// An unknown slug should hand back the list rather than fail blankly.
func TestUpdateStyleBriefListsSectionsWhenTheSlugIsWrong(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	if _, err := conn.Exec(
		`INSERT INTO style_brief_sections (slug, title, position) VALUES ('palette', 'Palette', 10)`); err != nil {
		t.Fatalf("seed section: %v", err)
	}

	_, _, err := UpdateStyleBrief(ctx, conn, "colours", "", "Text.", "why")
	if err == nil || !strings.Contains(err.Error(), "palette") {
		t.Errorf("err = %v, want the valid slugs listed", err)
	}
}

func TestUpdateStyleBriefCreatesASectionWhenGivenATitle(t *testing.T) {
	ctx := context.Background()
	conn := testDB(t)

	_, created, err := UpdateStyleBrief(ctx, conn, "gym", "Gym Kit",
		"Nike trainers only. Contacts, not glasses.", "New category of rule.")
	if err != nil {
		t.Fatalf("UpdateStyleBrief: %v", err)
	}
	if !created {
		t.Error("created = false, want true for a new section")
	}

	brief, err := StyleBrief(ctx, conn)
	if err != nil {
		t.Fatalf("StyleBrief: %v", err)
	}
	if !strings.Contains(brief, "Gym Kit") {
		t.Error("the new section is not being served")
	}
}
