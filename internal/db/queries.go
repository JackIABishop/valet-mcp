package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// Item is a wardrobe item with its rotation state resolved.
//
// Fields use omitempty throughout: the assistant reads these as JSON, and a
// wardrobe of 200 items repeating a dozen nulls each is tokens spent saying
// nothing.
type Item struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Category    string `json:"category"`
	Subcategory string `json:"subcategory,omitempty"`
	ColourTemp  string `json:"colour_temp,omitempty"`
	Colour      string `json:"colour,omitempty"`
	Formality   string `json:"formality,omitempty"`
	Season      string `json:"season,omitempty"`
	Status      string `json:"status"`
	Location    string `json:"location"`
	Brand       string `json:"brand,omitempty"`
	Size        string `json:"size,omitempty"`

	// Notes carry per-item styling rules — "never tucked", "trainers only".
	// Always returned: a rule the assistant has to make a second call to find
	// is a rule it will sometimes miss.
	Notes string `json:"notes,omitempty"`

	WearCount     int    `json:"wear_count"`
	LastWorn      string `json:"last_worn,omitempty"`
	DaysSinceWorn *int   `json:"days_since_worn,omitempty"`
	OnCooldown    bool   `json:"on_cooldown,omitempty"`
	CooldownDays  int    `json:"cooldown_days"`
	IsStale       bool   `json:"is_stale,omitempty"`
	NeverWorn     bool   `json:"never_worn,omitempty"`
}

// ItemFilter narrows a wardrobe query. Zero values mean "no constraint".
type ItemFilter struct {
	Category           string
	ColourTemp         string
	Formality          string
	Season             string
	Status             string
	IncludeAllStatuses bool
	Location           string
	ExcludeOnCooldown  bool
	NotWornSince       string // ISO date; also matches items never worn
	ThresholdDays      int    // stale override, in days
}

// ListItems returns items matching the filter, with rotation state attached.
//
// Status defaults to active: a fit should not be built from things that have
// been donated or are still on a wishlist.
func ListItems(ctx context.Context, conn *sql.DB, f ItemFilter) ([]Item, error) {
	var (
		where []string
		args  []any
	)

	add := func(clause string, value any) {
		where = append(where, clause)
		args = append(args, value)
	}

	if f.Category != "" {
		add("category = ?", f.Category)
	}
	if f.ColourTemp != "" {
		add("colour_temp = ?", f.ColourTemp)
	}
	if f.Formality != "" {
		add("formality = ?", f.Formality)
	}
	if f.Season != "" {
		// all-season pieces are valid answers to any seasonal question.
		where = append(where, "(season = ? OR season = 'all-season')")
		args = append(args, f.Season)
	}
	if f.Location != "" {
		add("location = ?", f.Location)
	}

	if f.Status != "" {
		add("status = ?", f.Status)
	} else if !f.IncludeAllStatuses {
		where = append(where, "status = 'active'")
	}

	if f.ExcludeOnCooldown {
		where = append(where, "on_cooldown = 0")
	}
	if f.NotWornSince != "" {
		where = append(where, "(last_worn IS NULL OR last_worn < ?)")
		args = append(args, f.NotWornSince)
	}
	if f.ThresholdDays > 0 {
		where = append(where,
			"(last_worn IS NULL OR julianday('now') - julianday(last_worn) > ?)")
		args = append(args, f.ThresholdDays)
	}

	// item_availability carries every field the tools need, so there is no join
	// here and no chance of an ambiguous column name.
	query := `
		SELECT item_id, name, category,
		       COALESCE(subcategory,''), COALESCE(colour_temp,''),
		       COALESCE(colour,''), COALESCE(formality,''),
		       COALESCE(season,''), status, location,
		       COALESCE(brand,''), COALESCE(size,''), COALESCE(notes,''),
		       wear_count, COALESCE(last_worn,''), days_since_worn,
		       on_cooldown, cooldown_days, is_stale, never_worn
		FROM item_availability`

	if len(where) > 0 {
		query += "\n\t\tWHERE " + strings.Join(where, "\n\t\t  AND ")
	}
	query += "\n\t\tORDER BY category, name"

	rows, err := conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query wardrobe items: %w", err)
	}
	defer rows.Close()

	// Empty rather than nil: a nil slice marshals to JSON null, and the
	// assistant should not have to handle two different shapes for "nothing".
	items := []Item{}
	for rows.Next() {
		var (
			it            Item
			daysSinceWorn sql.NullInt64
			onCooldown    int
			isStale       int
			neverWorn     int
		)
		err := rows.Scan(
			&it.ID, &it.Name, &it.Category, &it.Subcategory, &it.ColourTemp,
			&it.Colour, &it.Formality, &it.Season, &it.Status, &it.Location,
			&it.Brand, &it.Size, &it.Notes,
			&it.WearCount, &it.LastWorn, &daysSinceWorn,
			&onCooldown, &it.CooldownDays, &isStale, &neverWorn,
		)
		if err != nil {
			return nil, fmt.Errorf("scan wardrobe item: %w", err)
		}
		if daysSinceWorn.Valid {
			days := int(daysSinceWorn.Int64)
			it.DaysSinceWorn = &days
		}
		it.OnCooldown = onCooldown == 1
		it.IsStale = isStale == 1
		it.NeverWorn = neverWorn == 1
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read wardrobe items: %w", err)
	}

	return items, nil
}

// StyleBrief returns the current styling rules as one markdown document.
//
// Whole, in position order, never truncated. The guarantee that nothing is held
// back is what lets the assistant treat a missing rule as proof the rule does
// not exist.
func StyleBrief(ctx context.Context, conn *sql.DB) (string, error) {
	rows, err := conn.QueryContext(ctx, `
		SELECT slug, title, body_md, updated_at
		FROM style_brief_current
		ORDER BY position, slug`)
	if err != nil {
		return "", fmt.Errorf("query style brief: %w", err)
	}
	defer rows.Close()

	var b strings.Builder
	sections := 0

	for rows.Next() {
		var slug, title, body, updatedAt string
		if err := rows.Scan(&slug, &title, &body, &updatedAt); err != nil {
			return "", fmt.Errorf("scan style brief section: %w", err)
		}
		if sections > 0 {
			b.WriteString("\n\n---\n\n")
		}
		// The slug is printed so a rule can be corrected without a second
		// call to find out what the section is called.
		fmt.Fprintf(&b, "## %s\n_section: `%s`_\n\n%s", title, slug, body)
		sections++
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("read style brief: %w", err)
	}

	if sections == 0 {
		return "", fmt.Errorf("style brief is empty: add sections with update_style_brief, or load some with valet import")
	}

	return b.String(), nil
}

// DirectionHealth is one fit direction measured against its rotation target.
type DirectionHealth struct {
	Name               string   `json:"name"`
	Occasion           string   `json:"occasion,omitempty"`
	Status             string   `json:"status"`
	TargetPerFortnight *float64 `json:"target_per_fortnight,omitempty"`
	WearsLast14Days    int      `json:"wears_last_14_days"`
	LastWorn           string   `json:"last_worn,omitempty"`
	DaysSinceWorn      *int     `json:"days_since_worn,omitempty"`
}

// ListDirectionHealth returns fortnightly usage for every non-retired direction.
func ListDirectionHealth(ctx context.Context, conn *sql.DB) ([]DirectionHealth, error) {
	rows, err := conn.QueryContext(ctx, `
		SELECT name, COALESCE(occasion,''), status, target_per_fortnight,
		       wears_last_14d, COALESCE(last_worn,''), days_since_worn
		FROM direction_health
		ORDER BY days_since_worn DESC NULLS FIRST, name`)
	if err != nil {
		return nil, fmt.Errorf("query direction health: %w", err)
	}
	defer rows.Close()

	var out []DirectionHealth
	for rows.Next() {
		var (
			d      DirectionHealth
			target sql.NullFloat64
			days   sql.NullInt64
		)
		if err := rows.Scan(&d.Name, &d.Occasion, &d.Status, &target,
			&d.WearsLast14Days, &d.LastWorn, &days); err != nil {
			return nil, fmt.Errorf("scan direction health: %w", err)
		}
		if target.Valid {
			t := target.Float64
			d.TargetPerFortnight = &t
		}
		if days.Valid {
			v := int(days.Int64)
			d.DaysSinceWorn = &v
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read direction health: %w", err)
	}

	return out, nil
}

// BriefSlugs lists the editable sections of the style brief.
func BriefSlugs(ctx context.Context, conn *sql.DB) ([]string, error) {
	rows, err := conn.QueryContext(ctx,
		`SELECT slug FROM style_brief_sections WHERE active = 1 ORDER BY position, slug`)
	if err != nil {
		return nil, fmt.Errorf("list style brief sections: %w", err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var slug string
		if err := rows.Scan(&slug); err != nil {
			return nil, fmt.Errorf("scan section slug: %w", err)
		}
		out = append(out, slug)
	}
	return out, rows.Err()
}

// UpdateStyleBrief writes a new version of a section, superseding the previous
// one rather than sitting alongside it.
//
// This is the structural fix for rules that contradict each other, the way
// they do in a long styling notes document: there is only ever one current
// version, and the
// old text stays readable in style_brief_versions without being served.
//
// A section that does not exist is created when a title is supplied, so a new
// kind of rule does not need a schema change.
func UpdateStyleBrief(ctx context.Context, conn *sql.DB, slug, title, bodyMD, note string) (int64, bool, error) {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return 0, false, fmt.Errorf("which section? give a slug")
	}
	if strings.TrimSpace(bodyMD) == "" {
		return 0, false, fmt.Errorf("the new text is empty; to remove a rule, rewrite the section without it")
	}
	if strings.TrimSpace(note) == "" {
		return 0, false, fmt.Errorf("a note explaining why the rule changed is required")
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, fmt.Errorf("begin style brief update: %w", err)
	}
	defer tx.Rollback()

	var sectionID int64
	created := false

	err = tx.QueryRowContext(ctx,
		`SELECT id FROM style_brief_sections WHERE slug = ?`, slug).Scan(&sectionID)
	switch {
	case err == sql.ErrNoRows:
		if strings.TrimSpace(title) == "" {
			known, listErr := briefSlugsTx(ctx, tx)
			if listErr != nil {
				return 0, false, listErr
			}
			return 0, false, fmt.Errorf(
				"no section %q; give a title to create it, or edit one of: %s",
				slug, strings.Join(known, ", "))
		}
		res, insErr := tx.ExecContext(ctx,
			`INSERT INTO style_brief_sections (slug, title, position) VALUES (?, ?, 500)`,
			slug, title)
		if insErr != nil {
			return 0, false, fmt.Errorf("create section %q: %w", slug, insErr)
		}
		if sectionID, err = res.LastInsertId(); err != nil {
			return 0, false, fmt.Errorf("id for new section %q: %w", slug, err)
		}
		created = true

	case err != nil:
		return 0, false, fmt.Errorf("look up section %q: %w", slug, err)

	default:
		if strings.TrimSpace(title) != "" {
			if _, err := tx.ExecContext(ctx,
				`UPDATE style_brief_sections SET title = ? WHERE id = ?`, title, sectionID); err != nil {
				return 0, false, fmt.Errorf("retitle section %q: %w", slug, err)
			}
		}
	}

	res, err := tx.ExecContext(ctx,
		`INSERT INTO style_brief_versions (section_id, body_md, note) VALUES (?, ?, ?)`,
		sectionID, bodyMD, note)
	if err != nil {
		return 0, false, fmt.Errorf("write new version of %q: %w", slug, err)
	}
	versionID, err := res.LastInsertId()
	if err != nil {
		return 0, false, fmt.Errorf("version id for %q: %w", slug, err)
	}

	action := "update"
	if created {
		action = "create"
	}
	if err := LogChange(tx, "style_brief", sectionID, action, slug+": "+note, "mcp"); err != nil {
		return 0, false, err
	}

	if err := tx.Commit(); err != nil {
		return 0, false, fmt.Errorf("commit style brief update: %w", err)
	}
	return versionID, created, nil
}

func briefSlugsTx(ctx context.Context, tx *sql.Tx) ([]string, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT slug FROM style_brief_sections WHERE active = 1 ORDER BY position, slug`)
	if err != nil {
		return nil, fmt.Errorf("list style brief sections: %w", err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var slug string
		if err := rows.Scan(&slug); err != nil {
			return nil, fmt.Errorf("scan section slug: %w", err)
		}
		out = append(out, slug)
	}
	return out, rows.Err()
}
