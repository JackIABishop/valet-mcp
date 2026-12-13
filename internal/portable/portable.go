// Package portable moves a whole wardrobe in and out of Valet as one JSON
// document: items, fit directions, the style brief, outfit history and
// settings.
//
// It is how a new user loads their wardrobe without writing SQL, how the demo
// is built, and a backup format that a person can read and edit.
package portable

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/JackIABishop/valet-mcp/internal/db"
	"github.com/JackIABishop/valet-mcp/internal/fit"
)

// FormatVersion is written to every export and checked on import.
const FormatVersion = 1

// Document is the whole of a wardrobe.
type Document struct {
	Valet      int               `json:"valet"`
	Settings   map[string]string `json:"settings,omitempty"`
	Categories []Category        `json:"categories,omitempty"`
	StyleBrief []Section         `json:"style_brief,omitempty"`
	Directions []db.Direction    `json:"directions,omitempty"`
	Items      []Item            `json:"items"`
	Outfits    []Outfit          `json:"outfits,omitempty"`
}

// Category overrides a category's rotation timings. Categories not listed
// keep Valet's defaults.
type Category struct {
	Category     string `json:"category"`
	CooldownDays int    `json:"cooldown_days"`
	StaleDays    int    `json:"stale_days"`
}

// Section is one section of the style brief, as it currently stands.
type Section struct {
	Slug     string `json:"slug"`
	Title    string `json:"title"`
	Position int    `json:"position,omitempty"`
	Body     string `json:"body_md"`
}

// Item is one wardrobe piece. Ref is any string unique within the document;
// outfits point at items by it.
type Item struct {
	Ref          string `json:"ref"`
	Name         string `json:"name"`
	Category     string `json:"category"`
	Subcategory  string `json:"subcategory,omitempty"`
	ColourTemp   string `json:"colour_temp,omitempty"`
	Colour       string `json:"colour,omitempty"`
	Formality    string `json:"formality,omitempty"`
	Season       string `json:"season,omitempty"`
	Status       string `json:"status,omitempty"`
	Location     string `json:"location,omitempty"`
	Brand        string `json:"brand,omitempty"`
	Size         string `json:"size,omitempty"`
	Notes        string `json:"notes,omitempty"`
	CooldownDays *int   `json:"cooldown_days,omitempty"`
	StaleDays    *int   `json:"stale_days,omitempty"`
	AcquiredOn   string `json:"acquired_on,omitempty"`
	ImageURL     string `json:"image_url,omitempty"`
}

// Outfit is one logged day.
type Outfit struct {
	WornOn      string       `json:"worn_on"`
	Title       string       `json:"title,omitempty"`
	Description string       `json:"description,omitempty"`
	Occasion    string       `json:"occasion,omitempty"`
	Direction   string       `json:"direction,omitempty"`
	Weather     db.Weather   `json:"weather,omitempty"`
	SPFNote     string       `json:"spf_note,omitempty"`
	ExtrasNote  string       `json:"extras_note,omitempty"`
	Notes       string       `json:"notes,omitempty"`
	Rating      *int         `json:"rating,omitempty"`
	Pieces      []OutfitLine `json:"pieces"`
}

// OutfitLine is one piece worn: the item's ref, its role on the fit card, and
// any detail of how it was worn.
type OutfitLine struct {
	Item   string `json:"item"`
	Role   string `json:"role"`
	Detail string `json:"detail,omitempty"`
}

// Read parses a document and checks its version.
func Read(r io.Reader) (Document, error) {
	var doc Document
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return doc, fmt.Errorf("read wardrobe document: %w", err)
	}
	if doc.Valet != FormatVersion {
		return doc, fmt.Errorf(`unsupported document version %d: expected "valet": %d`, doc.Valet, FormatVersion)
	}
	return doc, nil
}

// Write encodes a document as indented JSON.
func Write(w io.Writer, doc Document) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(doc)
}

// ShiftOutfits moves every outfit date by the same amount so the most recent
// one lands on latest. The demo uses it so that "worn three days ago" stays
// true whenever the demo is built.
func (d *Document) ShiftOutfits(latest time.Time) error {
	var newest time.Time
	for _, o := range d.Outfits {
		t, err := time.Parse(time.DateOnly, o.WornOn)
		if err != nil {
			return fmt.Errorf("outfit date %q: %w", o.WornOn, err)
		}
		if t.After(newest) {
			newest = t
		}
	}
	if newest.IsZero() {
		return nil
	}
	shift := latest.Truncate(24 * time.Hour).Sub(newest)
	for i := range d.Outfits {
		t, _ := time.Parse(time.DateOnly, d.Outfits[i].WornOn)
		d.Outfits[i].WornOn = t.Add(shift).Format(time.DateOnly)
	}
	return nil
}

// Import loads doc into an empty database, all or nothing.
//
// It refuses a database that already holds items, outfits or a style brief:
// merging two wardrobes needs decisions this function cannot make, and a
// half-merged one is worse than either.
func Import(ctx context.Context, conn *sql.DB, doc Document) (retErr error) {
	if err := mustBeEmpty(ctx, conn); err != nil {
		return err
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin import: %w", err)
	}
	defer func() {
		if retErr != nil {
			tx.Rollback()
		}
	}()

	for key, value := range doc.Settings {
		if _, ok := db.KnownSettings[key]; !ok {
			return fmt.Errorf("setting %q: %w", key, db.ErrUnknownSetting)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO settings (key, value) VALUES (?, ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value); err != nil {
			return fmt.Errorf("setting %q: %w", key, err)
		}
	}

	for _, c := range doc.Categories {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO category_defaults (category, cooldown_days, stale_days) VALUES (?, ?, ?)
			ON CONFLICT(category) DO UPDATE SET cooldown_days = excluded.cooldown_days, stale_days = excluded.stale_days`,
			c.Category, c.CooldownDays, c.StaleDays); err != nil {
			return fmt.Errorf("category %q: %w", c.Category, err)
		}
	}

	for i, s := range doc.StyleBrief {
		if strings.TrimSpace(s.Slug) == "" || strings.TrimSpace(s.Title) == "" || strings.TrimSpace(s.Body) == "" {
			return fmt.Errorf("style brief section %d needs a slug, a title and body_md", i+1)
		}
		position := s.Position
		if position == 0 {
			position = (i + 1) * 10
		}
		res, err := tx.ExecContext(ctx,
			`INSERT INTO style_brief_sections (slug, title, position) VALUES (?, ?, ?)`,
			s.Slug, s.Title, position)
		if err != nil {
			return fmt.Errorf("style brief section %q: %w", s.Slug, err)
		}
		id, _ := res.LastInsertId()
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO style_brief_versions (section_id, body_md, note) VALUES (?, ?, 'imported')`,
			id, s.Body); err != nil {
			return fmt.Errorf("style brief section %q: %w", s.Slug, err)
		}
	}

	directionIDs := make(map[string]int64, len(doc.Directions))
	for _, d := range doc.Directions {
		status := d.Status
		if status == "" {
			status = "active"
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO directions (name, description, occasion, target_per_fortnight, status)
			VALUES (?, ?, ?, ?, ?)`,
			d.Name, nullable(d.Description), nullable(d.Occasion), d.TargetPerFortnight, status)
		if err != nil {
			return fmt.Errorf("direction %q: %w", d.Name, err)
		}
		directionIDs[d.Name], _ = res.LastInsertId()
	}

	itemIDs := make(map[string]int64, len(doc.Items))
	for _, it := range doc.Items {
		if it.Ref == "" {
			return fmt.Errorf("item %q has no ref", it.Name)
		}
		if _, dup := itemIDs[it.Ref]; dup {
			return fmt.Errorf("item ref %q is used twice", it.Ref)
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO items
			  (name, category, subcategory, colour_temp, colour, formality, season,
			   status, location, brand, size, notes, cooldown_days, stale_days,
			   acquired_on, image_url)
			VALUES (?, ?, ?, ?, ?, ?, ?, COALESCE(?, 'active'), COALESCE(?, 'wardrobe'), ?, ?, ?, ?, ?, ?, ?)`,
			it.Name, it.Category, nullable(it.Subcategory), nullable(it.ColourTemp),
			nullable(it.Colour), nullable(it.Formality), nullable(it.Season),
			nullable(it.Status), nullable(it.Location), nullable(it.Brand),
			nullable(it.Size), nullable(it.Notes), it.CooldownDays, it.StaleDays,
			nullable(it.AcquiredOn), nullable(it.ImageURL))
		if err != nil {
			return fmt.Errorf("item %q: %w", it.Name, explain(err))
		}
		itemIDs[it.Ref], _ = res.LastInsertId()
	}

	for _, o := range doc.Outfits {
		if _, err := time.Parse(time.DateOnly, o.WornOn); err != nil {
			return fmt.Errorf("outfit date %q must be YYYY-MM-DD", o.WornOn)
		}
		if len(o.Pieces) == 0 {
			return fmt.Errorf("outfit on %s has no pieces", o.WornOn)
		}
		var directionID any
		if o.Direction != "" {
			id, ok := directionIDs[o.Direction]
			if !ok {
				return fmt.Errorf("outfit on %s names direction %q, which is not in the document", o.WornOn, o.Direction)
			}
			directionID = id
		}
		occasion := o.Occasion
		if occasion == "" {
			occasion = "casual"
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO outfits
			  (worn_on, title, description, occasion, direction_id,
			   weather_emoji, weather_temp_c, weather_low_c, weather_rain_pct,
			   weather_conditions, uv_index, spf_note, extras_note, rating, notes)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			o.WornOn, nullable(o.Title), nullable(o.Description), occasion, directionID,
			nullable(o.Weather.Emoji), o.Weather.TempC, o.Weather.LowC, o.Weather.RainPct,
			nullable(o.Weather.Conditions), o.Weather.UVIndex,
			nullable(o.SPFNote), nullable(o.ExtrasNote), o.Rating, nullable(o.Notes))
		if err != nil {
			return fmt.Errorf("outfit on %s: %w", o.WornOn, explain(err))
		}
		outfitID, _ := res.LastInsertId()

		for _, p := range o.Pieces {
			itemID, ok := itemIDs[p.Item]
			if !ok {
				return fmt.Errorf("outfit on %s wears %q, which is not an item ref in the document", o.WornOn, p.Item)
			}
			if !fit.KnownRole(p.Role) {
				return fmt.Errorf("outfit on %s: %q is not a fit card role (valid: %s)",
					o.WornOn, p.Role, strings.Join(fit.Roles(), ", "))
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO outfit_items (outfit_id, item_id, role, detail) VALUES (?, ?, ?, ?)`,
				outfitID, itemID, p.Role, nullable(p.Detail)); err != nil {
				return fmt.Errorf("outfit on %s, item %q: %w", o.WornOn, p.Item, err)
			}
		}
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO change_log (entity_type, action, note, source)
		VALUES ('wardrobe', 'import', ?, 'import')`,
		fmt.Sprintf("%d items, %d outfits, %d brief sections", len(doc.Items), len(doc.Outfits), len(doc.StyleBrief))); err != nil {
		return fmt.Errorf("record import: %w", err)
	}

	return tx.Commit()
}

// Export reads the whole wardrobe into a document. Only the current version
// of each style brief section is included; history stays in the database.
func Export(ctx context.Context, conn *sql.DB) (Document, error) {
	doc := Document{Valet: FormatVersion, Items: []Item{}}

	settings, err := db.Settings(ctx, conn)
	if err != nil {
		return doc, err
	}
	if len(settings) > 0 {
		doc.Settings = make(map[string]string, len(settings))
		for _, kv := range settings {
			doc.Settings[kv[0]] = kv[1]
		}
	}

	if err := collect(ctx, conn, `SELECT category, cooldown_days, stale_days FROM category_defaults ORDER BY category`,
		func(rows *sql.Rows) error {
			var c Category
			if err := rows.Scan(&c.Category, &c.CooldownDays, &c.StaleDays); err != nil {
				return err
			}
			doc.Categories = append(doc.Categories, c)
			return nil
		}); err != nil {
		return doc, fmt.Errorf("export categories: %w", err)
	}

	if err := collect(ctx, conn, `SELECT slug, title, position, body_md FROM style_brief_current ORDER BY position, slug`,
		func(rows *sql.Rows) error {
			var s Section
			if err := rows.Scan(&s.Slug, &s.Title, &s.Position, &s.Body); err != nil {
				return err
			}
			doc.StyleBrief = append(doc.StyleBrief, s)
			return nil
		}); err != nil {
		return doc, fmt.Errorf("export style brief: %w", err)
	}

	if doc.Directions, err = db.ListDirections(ctx, conn); err != nil {
		return doc, err
	}

	if err := collect(ctx, conn, `
		SELECT id, name, category, COALESCE(subcategory,''), COALESCE(colour_temp,''),
		       COALESCE(colour,''), COALESCE(formality,''), COALESCE(season,''),
		       status, location, COALESCE(brand,''), COALESCE(size,''), COALESCE(notes,''),
		       cooldown_days, stale_days, COALESCE(acquired_on,''), COALESCE(image_url,'')
		FROM items ORDER BY id`,
		func(rows *sql.Rows) error {
			var it Item
			var id int64
			var cooldown, stale sql.NullInt64
			if err := rows.Scan(&id, &it.Name, &it.Category, &it.Subcategory, &it.ColourTemp,
				&it.Colour, &it.Formality, &it.Season, &it.Status, &it.Location, &it.Brand,
				&it.Size, &it.Notes, &cooldown, &stale, &it.AcquiredOn, &it.ImageURL); err != nil {
				return err
			}
			it.Ref = itemRef(id)
			it.CooldownDays = nullInt(cooldown)
			it.StaleDays = nullInt(stale)
			doc.Items = append(doc.Items, it)
			return nil
		}); err != nil {
		return doc, fmt.Errorf("export items: %w", err)
	}

	pieces := map[int64][]OutfitLine{}
	if err := collect(ctx, conn, `
		SELECT oi.outfit_id, oi.item_id, oi.role, COALESCE(oi.detail,'')
		FROM outfit_items oi ORDER BY oi.outfit_id, oi.rowid`,
		func(rows *sql.Rows) error {
			var outfitID, itemID int64
			var l OutfitLine
			if err := rows.Scan(&outfitID, &itemID, &l.Role, &l.Detail); err != nil {
				return err
			}
			l.Item = itemRef(itemID)
			pieces[outfitID] = append(pieces[outfitID], l)
			return nil
		}); err != nil {
		return doc, fmt.Errorf("export outfit pieces: %w", err)
	}

	if err := collect(ctx, conn, `
		SELECT o.id, o.worn_on, COALESCE(o.title,''), COALESCE(o.description,''), o.occasion,
		       COALESCE(d.name,''), COALESCE(o.weather_emoji,''), o.weather_temp_c, o.weather_low_c,
		       o.weather_rain_pct, COALESCE(o.weather_conditions,''), o.uv_index,
		       COALESCE(o.spf_note,''), COALESCE(o.extras_note,''), COALESCE(o.notes,''), o.rating
		FROM outfits o LEFT JOIN directions d ON d.id = o.direction_id
		ORDER BY o.worn_on`,
		func(rows *sql.Rows) error {
			var o Outfit
			var id int64
			var temp, low sql.NullFloat64
			var rain, uv, rating sql.NullInt64
			if err := rows.Scan(&id, &o.WornOn, &o.Title, &o.Description, &o.Occasion, &o.Direction,
				&o.Weather.Emoji, &temp, &low, &rain, &o.Weather.Conditions, &uv,
				&o.SPFNote, &o.ExtrasNote, &o.Notes, &rating); err != nil {
				return err
			}
			o.Weather.TempC = nullFloat(temp)
			o.Weather.LowC = nullFloat(low)
			o.Weather.RainPct = nullInt(rain)
			o.Weather.UVIndex = nullInt(uv)
			o.Rating = nullInt(rating)
			o.Pieces = pieces[id]
			doc.Outfits = append(doc.Outfits, o)
			return nil
		}); err != nil {
		return doc, fmt.Errorf("export outfits: %w", err)
	}

	return doc, nil
}

func mustBeEmpty(ctx context.Context, conn *sql.DB) error {
	var counts []string
	for _, table := range []string{"items", "outfits", "style_brief_sections", "directions"} {
		var n int
		// table comes from the fixed list above, never from input.
		if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			return fmt.Errorf("check %s: %w", table, err)
		}
		if n > 0 {
			counts = append(counts, fmt.Sprintf("%d %s", n, strings.ReplaceAll(table, "_", " ")))
		}
	}
	if len(counts) > 0 {
		sort.Strings(counts)
		return fmt.Errorf("the database is not empty (%s): import into a new database file", strings.Join(counts, ", "))
	}
	return nil
}

func collect(ctx context.Context, conn *sql.DB, query string, row func(*sql.Rows) error) error {
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := row(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// explain turns the constraint failures a hand-written document is most likely
// to hit into something that says which value is wrong.
func explain(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "FOREIGN KEY"):
		return fmt.Errorf("%w (is the category one Valet knows? see `valet categories`)", err)
	case strings.Contains(msg, "CHECK"):
		return fmt.Errorf("%w (a value is outside its allowed set: check colour_temp, formality, season, status, location and rating)", err)
	case strings.Contains(msg, "UNIQUE") && strings.Contains(msg, "worn_on"):
		return fmt.Errorf("%w (one outfit per date)", err)
	}
	return err
}

func itemRef(id int64) string { return fmt.Sprintf("item-%d", id) }

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	i := int(v.Int64)
	return &i
}

func nullFloat(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}
