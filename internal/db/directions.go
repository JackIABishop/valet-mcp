package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// Direction is a named fit archetype to rotate across: a look, not a garment.
type Direction struct {
	Name               string   `json:"name"`
	Description        string   `json:"description,omitempty"`
	Occasion           string   `json:"occasion,omitempty"`
	TargetPerFortnight *float64 `json:"target_per_fortnight,omitempty"`
	Status             string   `json:"status,omitempty"`
}

// AddDirection creates a fit direction. Status defaults to active.
func AddDirection(ctx context.Context, conn *sql.DB, d Direction) (int64, error) {
	if strings.TrimSpace(d.Name) == "" {
		return 0, fmt.Errorf("a direction needs a name")
	}
	if d.Status == "" {
		d.Status = "active"
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, `
		INSERT INTO directions (name, description, occasion, target_per_fortnight, status)
		VALUES (?, ?, ?, ?, ?)`,
		d.Name, nullable(d.Description), nullable(d.Occasion), d.TargetPerFortnight, d.Status)
	if err != nil {
		return 0, fmt.Errorf("insert direction %q: %w", d.Name, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read new direction id: %w", err)
	}
	if err := LogChange(tx, "direction", id, "create", "", "app"); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// ListDirections returns every direction, retired ones included, by name.
func ListDirections(ctx context.Context, conn *sql.DB) ([]Direction, error) {
	rows, err := conn.QueryContext(ctx, `
		SELECT name, COALESCE(description,''), COALESCE(occasion,''), target_per_fortnight, status
		FROM directions ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("query directions: %w", err)
	}
	defer rows.Close()

	var out []Direction
	for rows.Next() {
		var d Direction
		var target sql.NullFloat64
		if err := rows.Scan(&d.Name, &d.Description, &d.Occasion, &target, &d.Status); err != nil {
			return nil, fmt.Errorf("scan direction: %w", err)
		}
		if target.Valid {
			v := target.Float64
			d.TargetPerFortnight = &v
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
