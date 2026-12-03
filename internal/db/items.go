package db

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// NewItem is a piece to add to the wardrobe.
type NewItem struct {
	Name        string `json:"name"`
	Category    string `json:"category"`
	Subcategory string `json:"subcategory,omitempty"`
	ColourTemp  string `json:"colour_temp,omitempty"`
	Colour      string `json:"colour,omitempty"`
	Formality   string `json:"formality,omitempty"`
	Season      string `json:"season,omitempty"`
	Status      string `json:"status,omitempty"`
	Location    string `json:"location,omitempty"`
	Brand       string `json:"brand,omitempty"`
	Size        string `json:"size,omitempty"`
	Notes       string `json:"notes,omitempty"`
}

// AddItem inserts a new wardrobe item and returns its id.
func AddItem(ctx context.Context, conn *sql.DB, in NewItem) (int64, error) {
	if strings.TrimSpace(in.Name) == "" {
		return 0, fmt.Errorf("an item needs a name")
	}
	if strings.TrimSpace(in.Category) == "" {
		return 0, fmt.Errorf("an item needs a category")
	}

	status := in.Status
	if status == "" {
		status = "active"
	}
	location := in.Location
	if location == "" {
		location = "wardrobe"
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin adding item: %w", err)
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, `
		INSERT INTO items
		  (name, category, subcategory, colour_temp, colour, formality,
		   season, status, location, brand, size, notes)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Name, in.Category, nullable(in.Subcategory), nullable(in.ColourTemp),
		nullable(in.Colour), nullable(in.Formality), nullable(in.Season),
		status, location, nullable(in.Brand), nullable(in.Size), nullable(in.Notes))
	if err != nil {
		return 0, fmt.Errorf("add item %q: %w", in.Name, err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("id for new item %q: %w", in.Name, err)
	}

	if err := LogChange(tx, "item", id, "create", "added "+in.Name, "mcp"); err != nil {
		return 0, err
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit new item %q: %w", in.Name, err)
	}
	return id, nil
}

// ItemUpdate carries the fields to change. A nil pointer means "leave alone",
// which is what makes clearing a field to empty distinguishable from not
// mentioning it.
type ItemUpdate struct {
	Name              *string `json:"name,omitempty"`
	Category          *string `json:"category,omitempty"`
	Subcategory       *string `json:"subcategory,omitempty"`
	ColourTemp        *string `json:"colour_temp,omitempty"`
	Colour            *string `json:"colour,omitempty"`
	Formality         *string `json:"formality,omitempty"`
	Season            *string `json:"season,omitempty"`
	Status            *string `json:"status,omitempty"`
	Location          *string `json:"location,omitempty"`
	Brand             *string `json:"brand,omitempty"`
	Size              *string `json:"size,omitempty"`
	Notes             *string `json:"notes,omitempty"`
	ImageURL          *string `json:"image_url,omitempty"`
	AcquiredOn        *string `json:"acquired_on,omitempty"`
	CooldownDays      *int    `json:"cooldown_days,omitempty"`
	StaleDays         *int    `json:"stale_days,omitempty"`
	ClearCooldownDays bool    `json:"clear_cooldown_days,omitempty"`
	ClearStaleDays    bool    `json:"clear_stale_days,omitempty"`
}

// FieldChange records one altered field, for the change log and for telling
// the user what actually happened.
type FieldChange struct {
	Field string `json:"field"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// UpdateItems applies the same update to one or more items and returns what
// changed. Bulk is the common case: correcting the season on eighty items one
// call at a time would be unusable.
//
// Fields already holding the requested value are skipped rather than logged, so
// the change log stays a record of real changes.
func UpdateItems(ctx context.Context, conn *sql.DB, ids []int64, u ItemUpdate) (map[int64][]FieldChange, error) {
	return UpdateItemsFrom(ctx, conn, ids, u, "mcp")
}

// UpdateItemsFrom applies an item update and attributes the audit entry to its
// caller. The MCP tools use "mcp"; the browser interface uses "app".
func UpdateItemsFrom(ctx context.Context, conn *sql.DB, ids []int64, u ItemUpdate, source string) (map[int64][]FieldChange, error) {
	if len(ids) == 0 {
		return nil, fmt.Errorf("no items to update")
	}

	columns := map[string]any{}
	addString := func(name string, v *string) {
		if v != nil {
			columns[name] = nullable(strings.TrimSpace(*v))
		}
	}
	addString("name", u.Name)
	addString("category", u.Category)
	addString("subcategory", u.Subcategory)
	addString("colour_temp", u.ColourTemp)
	addString("colour", u.Colour)
	addString("formality", u.Formality)
	addString("season", u.Season)
	addString("status", u.Status)
	addString("location", u.Location)
	addString("brand", u.Brand)
	addString("size", u.Size)
	addString("notes", u.Notes)
	addString("image_url", u.ImageURL)
	addString("acquired_on", u.AcquiredOn)
	if u.ClearCooldownDays {
		columns["cooldown_days"] = nil
	} else if u.CooldownDays != nil {
		columns["cooldown_days"] = *u.CooldownDays
	}
	if u.ClearStaleDays {
		columns["stale_days"] = nil
	} else if u.StaleDays != nil {
		columns["stale_days"] = *u.StaleDays
	}

	if len(columns) == 0 {
		return nil, fmt.Errorf("nothing to change: no fields were given")
	}

	// name and category are not nullable, so refuse to blank them rather than
	// letting SQLite report a constraint failure the assistant cannot act on.
	for _, required := range []string{"name", "category"} {
		if v, ok := columns[required]; ok && v == nil {
			return nil, fmt.Errorf("%s cannot be cleared", required)
		}
	}

	names := make([]string, 0, len(columns))
	for name := range columns {
		names = append(names, name)
	}
	sort.Strings(names) // deterministic statements and change-log ordering

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin updating items: %w", err)
	}
	defer tx.Rollback()

	changes := make(map[int64][]FieldChange, len(ids))

	for _, id := range ids {
		before, err := readColumns(ctx, tx, id, names)
		if err != nil {
			return nil, err
		}

		var applied []FieldChange
		set := make([]string, 0, len(names))
		args := make([]any, 0, len(names)+1)
		locationChanged := false

		for _, name := range names {
			to := asText(columns[name])
			if before[name] == to {
				continue
			}
			applied = append(applied, FieldChange{Field: name, From: before[name], To: to})
			set = append(set, name+" = ?")
			args = append(args, columns[name])
			if name == "location" {
				locationChanged = true
			}
		}

		if len(applied) == 0 {
			continue
		}

		// Stamp the move date whenever the location actually changes, so
		// "when did I put this away" stays answerable.
		for _, c := range applied {
			if c.Field == "location" {
				set = append(set, "location_changed_at = datetime('now')")
				break
			}
		}

		args = append(args, id)
		if locationChanged {
			set = append(set, "location_changed_at = datetime('now')")
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE items SET `+strings.Join(set, ", ")+` WHERE id = ?`, args...); err != nil {
			return nil, fmt.Errorf("update item %d: %w", id, err)
		}

		for _, c := range applied {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO change_log (entity_type, entity_id, action, field, old_value, new_value, source)
				VALUES ('item', ?, 'update', ?, ?, ?, ?)`,
				id, c.Field, nullable(c.From), nullable(c.To), source); err != nil {
				return nil, fmt.Errorf("log change to %s on item %d: %w", c.Field, id, err)
			}
		}

		changes[id] = applied
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit item updates: %w", err)
	}
	return changes, nil
}

// readColumns fetches the current values of the named columns as text, so they
// can be compared and recorded uniformly.
func readColumns(ctx context.Context, tx *sql.Tx, id int64, names []string) (map[string]string, error) {
	query := `SELECT ` + strings.Join(names, ", ") + ` FROM items WHERE id = ?`

	holders := make([]any, len(names))
	values := make([]sql.NullString, len(names))
	for i := range values {
		holders[i] = &values[i]
	}

	if err := tx.QueryRowContext(ctx, query, id).Scan(holders...); err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("no item with id %d", id)
		}
		return nil, fmt.Errorf("read item %d: %w", id, err)
	}

	out := make(map[string]string, len(names))
	for i, name := range names {
		if values[i].Valid {
			out[name] = values[i].String
		}
	}
	return out, nil
}

func asText(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case int:
		return fmt.Sprintf("%d", t)
	default:
		return fmt.Sprintf("%v", t)
	}
}

// storableCategories are the things that actually go into the storage wardrobe
// at a changeover. A fragrance or a watch can be seasonal in use without ever
// being boxed up, and proposing to store one is noise in an otherwise useful
// plan.
var storableCategories = []string{
	"top", "bottom", "shorts", "outerwear", "suit", "footwear", "glove", "headwear",
}

func storable(category string) bool {
	for _, c := range storableCategories {
		if c == category {
			return true
		}
	}
	return false
}

// oppositeSeason returns the season whose clothes have no business being in the
// wardrobe when the given season starts. Transitional and all-season pieces
// never go away, so they have no opposite.
func oppositeSeason(season string) string {
	switch season {
	case "summer":
		return "winter"
	case "winter":
		return "summer"
	default:
		return ""
	}
}

// Changeover is the twice-yearly swap between the main wardrobe and storage.
type Changeover struct {
	Season       string `json:"season"`
	ToStorage    []Item `json:"to_storage"`
	ToWardrobe   []Item `json:"to_wardrobe"`
	Unclassified int    `json:"items_with_no_stated_season"`
}

// PlanChangeover works out what should move in each direction for a season.
//
// It reports how many items have a season that was never actually stated,
// because the plan is only as good as that column — and after the initial import
// most of it was a placeholder rather than a finding.
func PlanChangeover(ctx context.Context, conn *sql.DB, season string) (Changeover, error) {
	switch season {
	case "summer", "winter", "transitional":
	default:
		return Changeover{}, fmt.Errorf(
			"season must be summer, winter or transitional, got %q", season)
	}

	plan := Changeover{Season: season, ToStorage: []Item{}, ToWardrobe: []Item{}}

	if away := oppositeSeason(season); away != "" {
		out, err := ListItems(ctx, conn, ItemFilter{Location: "wardrobe", Season: away})
		if err != nil {
			return plan, fmt.Errorf("plan what goes to storage: %w", err)
		}
		// ListItems folds in all-season pieces, which stay put year round.
		for _, it := range out {
			if it.Season == away && storable(it.Category) {
				plan.ToStorage = append(plan.ToStorage, it)
			}
		}
	}

	back, err := ListItems(ctx, conn, ItemFilter{Location: "storage", Season: season})
	if err != nil {
		return plan, fmt.Errorf("plan what comes out of storage: %w", err)
	}
	for _, it := range back {
		if storable(it.Category) {
			plan.ToWardrobe = append(plan.ToWardrobe, it)
		}
	}

	// Only genuinely undecided items count, and only in categories this plan
	// could act on. all-season is a decision — most of the wardrobe really is
	// worn year round — so counting it as a gap would cry wolf forever.
	if err := conn.QueryRowContext(ctx, `
		SELECT count(*) FROM items
		WHERE status = 'active' AND season IS NULL
		  AND category IN ('top','bottom','shorts','outerwear','suit','footwear','glove','headwear')`,
	).Scan(&plan.Unclassified); err != nil {
		return plan, fmt.Errorf("count items with no stated season: %w", err)
	}

	return plan, nil
}
