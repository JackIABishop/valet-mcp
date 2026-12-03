package db

import (
	"context"
	"database/sql"
	"errors"
)

// LoadDemo populates an empty database with fictional items and preferences.
func LoadDemo(ctx context.Context, conn *sql.DB) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var count int
	err = tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM items) + (SELECT count(*) FROM outfits) + (SELECT count(*) FROM style_brief_sections) + (SELECT count(*) FROM directions)`).Scan(&count)
	if err != nil {
		return err
	}
	if count != 0 {
		return errors.New("demo requires an empty database; existing data was not changed")
	}
	_, err = tx.ExecContext(ctx, `
 INSERT INTO items (name,category,colour,colour_temp,season) VALUES
 ('Example white shirt','top','white','cool','all-season'),
 ('Example navy trousers','bottom','navy','cool','all-season'),
 ('Example black boots','footwear','black','cool','all-season');
 INSERT INTO style_brief_sections (slug,title,position) VALUES ('preferences','Your preferences',10);
 INSERT INTO style_brief_versions (section_id,body_md,note)
 SELECT id,'This is fictional starter data. Ask the user about their location, occasions, palette and preferred formality. Confirm an outfit before logging it. Replace this section with the user’s own preferences.','Synthetic demo'
 FROM style_brief_sections WHERE slug='preferences';
 INSERT INTO directions (name,description,occasion) VALUES ('Everyday','An optional example direction.','casual');`)
	if err != nil {
		return err
	}
	return tx.Commit()
}
