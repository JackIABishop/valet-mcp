package db

import (
	"context"
	"database/sql"
	"fmt"
)

// EditableItem is the complete set of user-managed fields for one item. The
// override pointers preserve the distinction between "use the category
// default" and an explicit zero-day override.
type EditableItem struct {
	ID               int64
	Name             string
	Category         string
	Subcategory      string
	ColourTemp       string
	Colour           string
	Formality        string
	Season           string
	Status           string
	Location         string
	Brand            string
	Size             string
	Notes            string
	ImageURL         string
	AcquiredOn       string
	CooldownOverride *int
	StaleOverride    *int
	CooldownDefault  int
	StaleDefault     int
}

// GetEditableItem returns one item with both its optional overrides and its
// category defaults, ready to populate the edit form.
func GetEditableItem(ctx context.Context, conn *sql.DB, id int64) (EditableItem, error) {
	var (
		it              EditableItem
		cooldown, stale sql.NullInt64
	)
	err := conn.QueryRowContext(ctx, `
		SELECT i.id, i.name, i.category, COALESCE(i.subcategory,''),
		       COALESCE(i.colour_temp,''), COALESCE(i.colour,''),
		       COALESCE(i.formality,''), COALESCE(i.season,''),
		       i.status, i.location, COALESCE(i.brand,''), COALESCE(i.size,''),
		       COALESCE(i.notes,''), COALESCE(i.image_url,''),
		       COALESCE(i.acquired_on,''), i.cooldown_days, i.stale_days,
		       cd.cooldown_days, cd.stale_days
		FROM items i
		JOIN category_defaults cd ON cd.category = i.category
		WHERE i.id = ?`, id).Scan(
		&it.ID, &it.Name, &it.Category, &it.Subcategory,
		&it.ColourTemp, &it.Colour, &it.Formality, &it.Season,
		&it.Status, &it.Location, &it.Brand, &it.Size, &it.Notes,
		&it.ImageURL, &it.AcquiredOn, &cooldown, &stale,
		&it.CooldownDefault, &it.StaleDefault,
	)
	if err == sql.ErrNoRows {
		return EditableItem{}, fmt.Errorf("no item with id %d", id)
	}
	if err != nil {
		return EditableItem{}, fmt.Errorf("read item %d: %w", id, err)
	}
	if cooldown.Valid {
		v := int(cooldown.Int64)
		it.CooldownOverride = &v
	}
	if stale.Valid {
		v := int(stale.Int64)
		it.StaleOverride = &v
	}
	return it, nil
}

// Categories returns the category vocabulary in display order.
func Categories(ctx context.Context, conn *sql.DB) ([]string, error) {
	rows, err := conn.QueryContext(ctx, `SELECT category FROM category_defaults ORDER BY category`)
	if err != nil {
		return nil, fmt.Errorf("list categories: %w", err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var category string
		if err := rows.Scan(&category); err != nil {
			return nil, fmt.Errorf("scan category: %w", err)
		}
		out = append(out, category)
	}
	return out, rows.Err()
}

// DirectionOption is a selectable, non-retired outfit direction.
type DirectionOption struct {
	Name     string
	Occasion string
}

func DirectionOptions(ctx context.Context, conn *sql.DB) ([]DirectionOption, error) {
	rows, err := conn.QueryContext(ctx, `
		SELECT name, COALESCE(occasion,'')
		FROM directions
		WHERE status <> 'retired'
		ORDER BY occasion, name`)
	if err != nil {
		return nil, fmt.Errorf("list directions: %w", err)
	}
	defer rows.Close()

	var out []DirectionOption
	for rows.Next() {
		var d DirectionOption
		if err := rows.Scan(&d.Name, &d.Occasion); err != nil {
			return nil, fmt.Errorf("scan direction: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
