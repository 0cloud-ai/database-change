package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/0cloud-ai/database-change/internal/model"
	"github.com/0cloud-ai/database-change/internal/source"
)

func (db DB) Adopt(ctx context.Context, g *source.Group, version int64, wait time.Duration) error {
	if len(g.Changes) == 0 || g.Changes[0].Version != version {
		return errors.New("adopt requires the first migration version")
	}
	c := g.Changes[0]
	if len(c.After) == 0 {
		return errors.New("an adoption baseline must establish a table")
	}
	for _, effect := range c.Up.Effects {
		if effect != nil {
			return errors.New("adoption baselines must contain only schema changes")
		}
	}
	names := make([]model.Name, 0, len(c.After))
	for _, t := range c.After.Tables() {
		names = append(names, t.Name)
	}
	return db.withWrite(ctx, g.ID, wait, func(s session) error {
		return s.tx(ctx, func(tx Queryer) error {
			state, err := db.State(ctx, tx, g.ID)
			if err != nil {
				return err
			}
			if state.Journal != nil {
				return errors.New("resolve interrupted migration before adoption")
			}
			if len(state.Applied) > 0 {
				if state.Baseline == version && matches(state.Applied[0], c) {
					return nil
				}
				return errors.New("group already has a migration history")
			}
			if err = db.driver.LockTables(ctx, tx, names); err != nil {
				return err
			}
			found, err := db.Inspect(ctx, tx, names, true)
			if err != nil {
				return err
			}
			if err = found.Diff(c.After); err != nil {
				return fmt.Errorf("live database differs from baseline: %w", err)
			}
			if err = db.claim(ctx, tx, g, version); err != nil {
				return err
			}
			groups, _, _, _ := db.names()
			if _, err = db.exec(ctx, tx, "UPDATE "+groups+" SET baseline=? WHERE group_id=?", version, g.ID); err != nil {
				return err
			}
			return db.record(ctx, tx, g.ID, "up", c)
		})
	})
}
