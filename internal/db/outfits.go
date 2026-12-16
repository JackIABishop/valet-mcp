package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// OutfitItem is one piece in a logged outfit. Either ItemID or Name identifies
// it; ItemID is preferred, since the assistant already has ids from
// get_wardrobe and a name can be ambiguous.
type OutfitItem struct {
	ItemID int64  `json:"item_id,omitempty"`
	Name   string `json:"name,omitempty"`
	Role   string `json:"role"`
	Detail string `json:"detail,omitempty"`
}

// Weather is the forecast as it stood when the fit was built. It is cached, not
// re-fetched: this records what the outfit was chosen for, not how the day
// turned out.
type Weather struct {
	Emoji      string   `json:"emoji,omitempty"`
	TempC      *float64 `json:"temp_c,omitempty"`
	LowC       *float64 `json:"low_c,omitempty"`
	RainPct    *int     `json:"rain_pct,omitempty"`
	Conditions string   `json:"conditions,omitempty"`
	UVIndex    *int     `json:"uv_index,omitempty"`
}

// OutfitInput is a fit to record.
type OutfitInput struct {
	WornOn      string
	Title       string
	Description string
	Occasion    string
	Direction   string
	Weather     Weather
	SPFNote     string
	ExtrasNote  string
	Notes       string
	Rating      *int
	Items       []OutfitItem

	// AddAnother records a further outfit for a date that already has one —
	// an evening fit after the office fit — instead of correcting it.
	AddAnother bool
	// OutfitID corrects that specific logged outfit, leaving any other outfit
	// on the same day alone.
	OutfitID int64
}

// LogResult says what LogOutfit did.
type LogResult struct {
	OutfitID int64
	// Action is "create" for a new outfit, "update" for a correction.
	Action string
	// SameDay lists the other outfits already logged for that date.
	SameDay []int64
}

// ResolvedItem is an outfit item matched to a real wardrobe row.
type ResolvedItem struct {
	ItemID   int64
	Name     string
	Role     string
	Detail   string
	Location string
}

// LogOutfit records an outfit.
//
// A day can hold several outfits, so what happens depends on what is asked:
//
//   - OutfitID set: correct that outfit in place. Its id is kept, and no other
//     outfit that day is touched.
//   - AddAnother set: add a further outfit for the date, whatever is there.
//   - Neither: create the day's outfit if there is none, or correct it if there
//     is exactly one — re-confirming an amended fit corrects the record rather
//     than leaving two versions of the same morning. With several outfits that
//     day it refuses, because it cannot know which one is meant.
func LogOutfit(ctx context.Context, conn *sql.DB, in OutfitInput) (int64, []ResolvedItem, error) {
	res, resolved, err := LogOutfitFrom(ctx, conn, in, "mcp")
	return res.OutfitID, resolved, err
}

// LogOutfitFrom records an outfit and attributes its audit entry to the caller.
func LogOutfitFrom(ctx context.Context, conn *sql.DB, in OutfitInput, source string) (LogResult, []ResolvedItem, error) {
	var none LogResult
	if strings.TrimSpace(in.WornOn) == "" {
		return none, nil, fmt.Errorf("worn_on is required (YYYY-MM-DD)")
	}
	if len(in.Items) == 0 {
		return none, nil, fmt.Errorf("an outfit needs at least one item")
	}
	if in.AddAnother && in.OutfitID > 0 {
		return none, nil, fmt.Errorf("give add_another or outfit_id, not both: one adds an outfit, the other corrects one")
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return none, nil, fmt.Errorf("begin logging outfit: %w", err)
	}
	defer tx.Rollback()

	resolved, err := resolveItems(ctx, tx, in.Items)
	if err != nil {
		return none, nil, err
	}

	var directionID any
	if in.Direction != "" {
		id, err := findDirection(ctx, tx, in.Direction)
		if err != nil {
			return none, nil, err
		}
		directionID = id
	}

	sameDay, err := outfitIDsOn(ctx, tx, in.WornOn)
	if err != nil {
		return none, nil, err
	}

	// target is the outfit being corrected; zero means a new one.
	var target int64
	switch {
	case in.OutfitID > 0:
		var wornOn string
		err := tx.QueryRowContext(ctx, `SELECT worn_on FROM outfits WHERE id = ?`, in.OutfitID).Scan(&wornOn)
		if err == sql.ErrNoRows {
			return none, nil, fmt.Errorf("no logged outfit with id %d", in.OutfitID)
		}
		if err != nil {
			return none, nil, fmt.Errorf("look up outfit %d: %w", in.OutfitID, err)
		}
		if wornOn != in.WornOn {
			return none, nil, fmt.Errorf("outfit %d is logged for %s, not %s; correct it with its own date",
				in.OutfitID, wornOn, in.WornOn)
		}
		target = in.OutfitID
	case in.AddAnother:
		// a new outfit alongside whatever is there
	case len(sameDay) == 1:
		target = sameDay[0]
	case len(sameDay) > 1:
		return none, nil, fmt.Errorf("%s already has %d outfits (ids %s): pass outfit_id to correct one, or add_another to add a further outfit",
			in.WornOn, len(sameDay), joinIDs(sameDay))
	}

	occasion := in.Occasion
	if occasion == "" {
		occasion = "casual"
	}
	cols := []any{
		in.WornOn, nullable(in.Title), nullable(in.Description), occasion, directionID,
		nullable(in.Weather.Emoji), in.Weather.TempC, in.Weather.LowC, in.Weather.RainPct,
		nullable(in.Weather.Conditions), in.Weather.UVIndex,
		nullable(in.SPFNote), nullable(in.ExtrasNote), in.Rating, nullable(in.Notes),
	}

	outfitID := target
	if target > 0 {
		// Correct in place, keeping the id so links to it (Things, notes) stay
		// good. The item list is replaced wholesale: it is authoritative, and a
		// partial update would leave pieces from a fit that was since changed.
		_, err := tx.ExecContext(ctx, `
			UPDATE outfits SET
			  worn_on = ?, title = ?, description = ?, occasion = ?, direction_id = ?,
			  weather_emoji = ?, weather_temp_c = ?, weather_low_c = ?, weather_rain_pct = ?,
			  weather_conditions = ?, uv_index = ?, spf_note = ?, extras_note = ?, rating = ?, notes = ?
			WHERE id = ?`, append(cols, target)...)
		if err != nil {
			return none, nil, fmt.Errorf("correct outfit %d: %w", target, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM outfit_items WHERE outfit_id = ?`, target); err != nil {
			return none, nil, fmt.Errorf("clear items of outfit %d: %w", target, err)
		}
	} else {
		res, err := tx.ExecContext(ctx, `
			INSERT INTO outfits
			  (worn_on, title, description, occasion, direction_id,
			   weather_emoji, weather_temp_c, weather_low_c, weather_rain_pct,
			   weather_conditions, uv_index, spf_note, extras_note, rating, notes)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, cols...)
		if err != nil {
			return none, nil, fmt.Errorf("insert outfit for %s: %w", in.WornOn, err)
		}
		if outfitID, err = res.LastInsertId(); err != nil {
			return none, nil, fmt.Errorf("outfit id for %s: %w", in.WornOn, err)
		}
	}

	for _, r := range resolved {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO outfit_items (outfit_id, item_id, role, detail) VALUES (?, ?, ?, ?)`,
			outfitID, r.ItemID, r.Role, nullable(r.Detail))
		if err != nil {
			return none, nil, fmt.Errorf("record %q as %s: %w", r.Name, r.Role, err)
		}
	}

	others := make([]int64, 0, len(sameDay))
	for _, id := range sameDay {
		if id != outfitID {
			others = append(others, id)
		}
	}

	action, note := "create", "logged outfit for "+in.WornOn
	switch {
	case target > 0:
		action, note = "update", fmt.Sprintf("corrected outfit %d for %s", target, in.WornOn)
	case len(others) > 0:
		note = fmt.Sprintf("logged a further outfit for %s alongside %s", in.WornOn, joinIDs(others))
	}
	if err := LogChange(tx, "outfit", outfitID, action, note, source); err != nil {
		return none, nil, err
	}

	if err := tx.Commit(); err != nil {
		return none, nil, fmt.Errorf("commit outfit for %s: %w", in.WornOn, err)
	}

	return LogResult{OutfitID: outfitID, Action: action, SameDay: others}, resolved, nil
}

func outfitIDsOn(ctx context.Context, tx *sql.Tx, wornOn string) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM outfits WHERE worn_on = ? ORDER BY id`, wornOn)
	if err != nil {
		return nil, fmt.Errorf("look up outfits for %s: %w", wornOn, err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan outfit for %s: %w", wornOn, err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func joinIDs(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprint(id)
	}
	return strings.Join(parts, ", ")
}

// resolveItems matches every supplied item to a wardrobe row, failing loudly
// rather than silently dropping one. An outfit missing a piece nobody noticed
// would quietly corrupt the wear history it exists to record.
func resolveItems(ctx context.Context, tx *sql.Tx, items []OutfitItem) ([]ResolvedItem, error) {
	out := make([]ResolvedItem, 0, len(items))

	for _, in := range items {
		if strings.TrimSpace(in.Role) == "" {
			return nil, fmt.Errorf("item %q has no role", in.Name)
		}

		var (
			id       int64
			name     string
			location string
			err      error
		)

		switch {
		case in.ItemID > 0:
			err = tx.QueryRowContext(ctx,
				`SELECT id, name, location FROM items WHERE id = ?`, in.ItemID,
			).Scan(&id, &name, &location)
			if err == sql.ErrNoRows {
				return nil, fmt.Errorf("no item with id %d", in.ItemID)
			}

		case strings.TrimSpace(in.Name) != "":
			id, name, location, err = findItemByName(ctx, tx, in.Name)

		default:
			return nil, fmt.Errorf("an outfit item needs either item_id or name")
		}

		if err != nil {
			return nil, err
		}

		out = append(out, ResolvedItem{
			ItemID: id, Name: name, Role: in.Role, Detail: in.Detail, Location: location,
		})
	}

	return out, nil
}

// findItemByName tries an exact match first, then a unique substring. An
// ambiguous name is an error listing the candidates, so the assistant can pick
// rather than guess.
func findItemByName(ctx context.Context, tx *sql.Tx, name string) (int64, string, string, error) {
	trimmed := strings.TrimSpace(name)

	var (
		id       int64
		found    string
		location string
	)
	err := tx.QueryRowContext(ctx,
		`SELECT id, name, location FROM items WHERE lower(name) = lower(?)`, trimmed,
	).Scan(&id, &found, &location)
	if err == nil {
		return id, found, location, nil
	}
	if err != sql.ErrNoRows {
		return 0, "", "", fmt.Errorf("look up item %q: %w", trimmed, err)
	}

	rows, err := tx.QueryContext(ctx,
		`SELECT id, name, location FROM items
		 WHERE lower(name) LIKE '%' || lower(?) || '%' AND status = 'active'
		 ORDER BY length(name)
		 LIMIT 6`, trimmed)
	if err != nil {
		return 0, "", "", fmt.Errorf("search for item %q: %w", trimmed, err)
	}
	defer rows.Close()

	type candidate struct {
		id       int64
		name     string
		location string
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.name, &c.location); err != nil {
			return 0, "", "", fmt.Errorf("scan candidate for %q: %w", trimmed, err)
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return 0, "", "", fmt.Errorf("read candidates for %q: %w", trimmed, err)
	}

	switch len(candidates) {
	case 0:
		return 0, "", "", fmt.Errorf("no wardrobe item matches %q", trimmed)
	case 1:
		c := candidates[0]
		return c.id, c.name, c.location, nil
	default:
		names := make([]string, 0, len(candidates))
		for _, c := range candidates {
			names = append(names, fmt.Sprintf("%q (id %d)", c.name, c.id))
		}
		return 0, "", "", fmt.Errorf("%q matches several items — use item_id: %s",
			trimmed, strings.Join(names, ", "))
	}
}

func findDirection(ctx context.Context, tx *sql.Tx, name string) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM directions
		 WHERE lower(name) = lower(?) OR lower(name) LIKE '%' || lower(?) || '%'
		 ORDER BY length(name) LIMIT 1`, name, name).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, fmt.Errorf("no direction matches %q", name)
	}
	if err != nil {
		return 0, fmt.Errorf("look up direction %q: %w", name, err)
	}
	return id, nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// LoggedOutfit is a recorded outfit with the pieces that were in it.
type LoggedOutfit struct {
	ID          int64        `json:"id"`
	WornOn      string       `json:"worn_on"`
	Title       string       `json:"title,omitempty"`
	Description string       `json:"description,omitempty"`
	Occasion    string       `json:"occasion"`
	Direction   string       `json:"direction,omitempty"`
	Weather     Weather      `json:"weather,omitempty"`
	Rating      *int         `json:"rating,omitempty"`
	Notes       string       `json:"notes,omitempty"`
	Items       []OutfitItem `json:"items"`
}

// ListOutfits returns logged outfits in a date range, newest first.
//
// The weather is returned exactly as it was cached when the fit was built. It
// is never refreshed: this records what the outfit was chosen for.
func ListOutfits(ctx context.Context, conn *sql.DB, from, to, occasion string, limit int) ([]LoggedOutfit, error) {
	var (
		where = []string{"1 = 1"}
		args  []any
	)
	if from != "" {
		where = append(where, "o.worn_on >= ?")
		args = append(args, from)
	}
	if to != "" {
		where = append(where, "o.worn_on <= ?")
		args = append(args, to)
	}
	if occasion != "" {
		where = append(where, "o.occasion = ?")
		args = append(args, occasion)
	}
	if limit <= 0 {
		limit = 30
	}
	args = append(args, limit)

	rows, err := conn.QueryContext(ctx, `
		SELECT o.id, o.worn_on, COALESCE(o.title,''), COALESCE(o.description,''),
		       o.occasion, COALESCE(d.name,''),
		       COALESCE(o.weather_emoji,''), o.weather_temp_c, o.weather_low_c,
		       o.weather_rain_pct, COALESCE(o.weather_conditions,''), o.uv_index,
		       o.rating, COALESCE(o.notes,'')
		FROM outfits o
		LEFT JOIN directions d ON d.id = o.direction_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY o.worn_on DESC, o.id DESC
		LIMIT ?`, args...)
	if err != nil {
		return nil, fmt.Errorf("query outfit history: %w", err)
	}
	defer rows.Close()

	var out []LoggedOutfit
	for rows.Next() {
		var (
			o                        LoggedOutfit
			tempC, lowC              sql.NullFloat64
			rainPct, uvIndex, rating sql.NullInt64
		)
		if err := rows.Scan(&o.ID, &o.WornOn, &o.Title, &o.Description,
			&o.Occasion, &o.Direction, &o.Weather.Emoji, &tempC, &lowC,
			&rainPct, &o.Weather.Conditions, &uvIndex, &rating, &o.Notes); err != nil {
			return nil, fmt.Errorf("scan outfit: %w", err)
		}
		if tempC.Valid {
			v := tempC.Float64
			o.Weather.TempC = &v
		}
		if lowC.Valid {
			v := lowC.Float64
			o.Weather.LowC = &v
		}
		if rainPct.Valid {
			v := int(rainPct.Int64)
			o.Weather.RainPct = &v
		}
		if uvIndex.Valid {
			v := int(uvIndex.Int64)
			o.Weather.UVIndex = &v
		}
		if rating.Valid {
			v := int(rating.Int64)
			o.Rating = &v
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read outfit history: %w", err)
	}

	for i := range out {
		items, err := outfitItems(ctx, conn, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Items = items
	}

	return out, nil
}

func outfitItems(ctx context.Context, conn *sql.DB, outfitID int64) ([]OutfitItem, error) {
	rows, err := conn.QueryContext(ctx, `
		SELECT i.id, i.name, oi.role, COALESCE(oi.detail,'')
		FROM outfit_items oi
		JOIN items i ON i.id = oi.item_id
		WHERE oi.outfit_id = ?
		ORDER BY oi.rowid`, outfitID)
	if err != nil {
		return nil, fmt.Errorf("query items for outfit %d: %w", outfitID, err)
	}
	defer rows.Close()

	var out []OutfitItem
	for rows.Next() {
		var it OutfitItem
		if err := rows.Scan(&it.ItemID, &it.Name, &it.Role, &it.Detail); err != nil {
			return nil, fmt.Errorf("scan item for outfit %d: %w", outfitID, err)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}
