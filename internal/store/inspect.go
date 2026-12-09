package store

import (
	"context"
	"fmt"
	"slices"

	"github.com/0cloud-ai/database-change/internal/model"
)

// Inspect uses the catalogs to read only the specified business tables.
func (db DB) Inspect(ctx context.Context, q Queryer, names []model.Name, requireAll bool) (model.Schema, error) {
	files := map[model.Name][]model.Statement{}
	for _, n := range names {
		ok, err := db.driver.Exists(ctx, q, n)
		if err != nil {
			return nil, err
		}
		if !ok {
			if requireAll {
				return nil, fmt.Errorf("table %s does not exist", n)
			}
			continue
		}
		text, err := db.driver.Definition(ctx, q, n)
		if err != nil {
			return nil, fmt.Errorf("inspect %s: %w", n, err)
		}
		statements, err := model.Parse(db.Dialect, text)
		if err != nil {
			return nil, fmt.Errorf("parse catalog DDL for %s: %w", n, err)
		}
		files[n] = statements
	}
	return model.ReadSnapshot(db.Dialect, files)
}

func (db DB) checkDML(ctx context.Context, tx Queryer, e *model.Effect) error {
	if err := db.driver.LockTables(ctx, tx, []model.Name{e.Table}); err != nil {
		return err
	}
	info, err := db.driver.SeedTable(ctx, tx, e.Table)
	if err != nil {
		return err
	}
	if info.Unsafe {
		return fmt.Errorf("table %s has an unsafe engine, trigger, rule or cascading reference", e.Table)
	}
	if len(info.Columns) != len(e.Values) {
		return fmt.Errorf("database columns for %s differ from the migration", e.Table)
	}
	for _, col := range info.Columns {
		if _, ok := e.Values[col]; !ok {
			return fmt.Errorf("unexpected database column %s.%s", e.Table, col)
		}
	}
	if !slices.Equal(info.Primary, e.Keys) {
		return fmt.Errorf("database primary key for %s differs from the migration", e.Table)
	}
	return nil
}
