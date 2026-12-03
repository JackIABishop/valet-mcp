package fit

import (
	"strings"
	"testing"
	"time"
)

func date(t *testing.T, iso string) time.Time {
	t.Helper()
	d, err := time.Parse("2006-01-02", iso)
	if err != nil {
		t.Fatalf("parse date %q: %v", iso, err)
	}
	return d
}

// A fictional reference outfit. The whole point of
// this format is that entries months apart still match each other, so this test
// pins the output byte for byte.
func TestRenderMatchesTheReferenceFit(t *testing.T) {
	f := Fit{
		Date:         date(t, "2026-09-04"),
		WeatherEmoji: "🌧️",
		Title:        "Office + Haircut",
		Description: "Simple black and grey, raincoat doing the work,\n" +
			"nothing precious for the walk to the barber.",
		Lines: []Line{
			{Role: "socks", Value: "White ankle trainer socks"},
			{Role: "top", Value: "Black cotton hoodie"},
			{Role: "trousers", Value: "Black jeans"},
			{Role: "layer", Value: "Navy Raincoat", Detail: "70% rain, gusty"},
			{Role: "belt", Value: "Cream/navy stretch woven belt"},
			{Role: "shoes", Value: "Trail trainers"},
			{Role: "watch", Value: "Steel sports watch", Detail: "black/tan NATO"},
			{Role: "whoop", Value: "Black fabric/black metal"},
			{Role: "ring", Value: "Silver ring"},
			{Role: "extras", Value: "Umbrella", Detail: "worth having despite the wind"},
			{Role: "fragrance", Value: "Example fragrance"},
		},
	}

	want := `🌧️ September 4 — Office + Haircut

Simple black and grey, raincoat doing the work,
nothing precious for the walk to the barber.

── CLOTHES ──
🧦 Socks: White ankle trainer socks
👕 Top: Black cotton hoodie
👖 Trousers: Black jeans
🧥 Layer: Navy Raincoat — 70% rain, gusty
👔 Belt: Cream/navy stretch woven belt
👞 Shoes: Trail trainers

── ACCESSORIES ──
⌚ Watch: Steel sports watch — black/tan NATO
⌚ Whoop: Black fabric/black metal
💍 Ring: Silver ring

── FINISHING ──
☔ Extras: Umbrella — worth having despite the wind
🌺 Fragrance: Example fragrance`

	if got := f.Render(); got != want {
		t.Errorf("Render() mismatch.\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// Lines are ordered by the layout, not by the order they were supplied. The
// assistant should not have to remember that socks come before the top.
func TestRenderOrdersByLayoutNotByInput(t *testing.T) {
	f := Fit{
		Date: date(t, "2026-09-04"),
		Lines: []Line{
			{Role: "shoes", Value: "Black monks"},
			{Role: "top", Value: "Grey quarter zip"},
			{Role: "socks", Value: "Navy ribbed"},
		},
	}

	body := f.Body()
	socks := strings.Index(body, "Socks:")
	top := strings.Index(body, "Top:")
	shoes := strings.Index(body, "Shoes:")

	if !(socks < top && top < shoes) {
		t.Errorf("lines are out of order:\n%s", body)
	}
}

// A fit with no layer, no sunglasses and no fragrance is normal. Empty roles
// are omitted, and a section with nothing in it does not print a bare header.
func TestRenderOmitsEmptyRolesAndSections(t *testing.T) {
	f := Fit{
		Date:  date(t, "2026-07-15"),
		Title: "WFH",
		Lines: []Line{
			{Role: "top", Value: "Black Uniqlo tee"},
			{Role: "trousers", Value: "Black jeans"},
			{Role: "layer", Value: "   "}, // whitespace counts as absent
		},
	}

	got := f.Render()

	for _, absent := range []string{"Layer:", "ACCESSORIES", "FINISHING", "Sunglasses:"} {
		if strings.Contains(got, absent) {
			t.Errorf("output should not contain %q:\n%s", absent, got)
		}
	}
	if !strings.Contains(got, "── CLOTHES ──") {
		t.Errorf("the section with content should still print:\n%s", got)
	}
}

// Heading is available independently of the rendered body.
func TestHeadingIncludesDateAndTitle(t *testing.T) {
	f := Fit{Date: date(t, "2026-09-04"), WeatherEmoji: "🌧️", Title: "Office + Haircut"}
	if got, want := f.Heading(), "🌧️ September 4 — Office + Haircut"; got != want {
		t.Errorf("Heading()=%q, want%q", got, want)
	}
}

func TestHeadingSurvivesMissingPieces(t *testing.T) {
	bare := Fit{Date: date(t, "2026-12-01")}
	if got, want := bare.Heading(), "December 1"; got != want {
		t.Errorf("Heading() = %q, want %q", got, want)
	}
}

func TestKnownRoleRejectsUnlayoutedRoles(t *testing.T) {
	for _, r := range []string{"top", "fragrance", "whoop"} {
		if !KnownRole(r) {
			t.Errorf("KnownRole(%q) = false, want true", r)
		}
	}
	if KnownRole("hat") {
		t.Error(`KnownRole("hat") = true; the layout calls it "headwear"`)
	}
}

// Glasses sits beside sunglasses in FINISHING, not instead of it — a day can
// carry either line depending on whether contacts or the prescription pair
// were worn, and the two are not mutually exclusive at the layout level.
func TestGlassesRendersAlongsideSunglasses(t *testing.T) {
	if !KnownRole("glasses") {
		t.Fatal(`KnownRole("glasses") = false, want true`)
	}

	f := Fit{
		Date: date(t, "2026-09-16"),
		Lines: []Line{
			{Role: "sunglasses", Value: "Cubitts Carnegie Bold"},
			{Role: "glasses", Value: "Cubitts Ampton Bold"},
		},
	}

	body := f.Body()
	sun := strings.Index(body, "Sunglasses:")
	glasses := strings.Index(body, "Glasses:")
	if sun < 0 || glasses < 0 {
		t.Fatalf("expected both lines in body:\n%s", body)
	}
	if sun > glasses {
		t.Errorf("Sunglasses should render before Glasses, matching the layout order:\n%s", body)
	}
}

func TestBodyRendersBothLayersInInputOrder(t *testing.T) {
	f := Fit{
		Lines: []Line{
			{Role: "layer", Value: "  "},
			{Role: "layer", Value: "Black half-zip", Detail: "slightly open"},
			{Role: "top", Value: "White tee"},
			{Role: "layer", Value: "Black wool bomber", Detail: "for the commute"},
		},
	}

	want := `── CLOTHES ──
👕 Top: White tee
🧥 Layer: Black half-zip — slightly open
🧥 Layer: Black wool bomber — for the commute`
	if got := f.Body(); got != want {
		t.Errorf("Body() mismatch.\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
