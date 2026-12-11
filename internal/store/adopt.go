package store

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/0cloud-ai/database-change/internal/model"
	"github.com/0cloud-ai/database-change/internal/source"
)

func (db DB) Adopt(ctx context.Context, g *source.Group, version int64, wait time.Duration) error {
	_, err := db.Execute(ctx, g, Command{Action: "adopt", Version: version}, wait)
	return err
}

func (db DB) planAdopt(ctx context.Context, q Queryer, g *source.Group, plan GroupPlan, version int64, writing bool) (GroupPlan, error) {
	if len(g.Changes) == 0 || g.Changes[0].Version != version {
		return plan, errors.New("adopt requires the first migration version")
	}
	c := g.Changes[0]
	if len(c.After) == 0 {
		return plan, errors.New("an adoption baseline must establish a table")
	}
	for _, effect := range c.Up.Effects {
		if effect != nil {
			return plan, errors.New("adoption baselines must contain only schema changes")
		}
	}
	if !utf8.ValidString(c.Up.Text) || !utf8.ValidString(c.Down.Text) {
		return plan, errors.New("adoption scripts must be UTF-8")
	}
	state := plan.State
	if state.Journal != nil {
		return plan, errors.New("resolve interrupted migration before adoption")
	}
	if len(state.Applied) > 0 {
		if state.Baseline == version && matches(state.Applied[0], c) {
			return plan, nil
		}
		return plan, errors.New("group already has a migration history")
	}
	if err := db.checkOwners(ctx, q, g, false); err != nil {
		return plan, err
	}
	names := make([]model.Name, 0, len(c.After))
	for _, t := range c.After.Tables() {
		names = append(names, t.Name)
	}
	if writing {
		if err := db.driver.LockTables(ctx, q, names); err != nil {
			return plan, err
		}
	}
	found, err := db.Inspect(ctx, q, names, true)
	if err != nil {
		return plan, err
	}
	if err := found.Diff(c.After); err != nil {
		return plan, fmt.Errorf("live database differs from baseline: %w", err)
	}
	groups, _, _, _ := db.names()
	ops := append(db.claimOperations(g, version),
		db.metadataSQL("UPDATE "+groups+" SET baseline=? WHERE group_id=?", version, g.ID),
		db.historyOperation(g.ID, "up", c))
	plan.Direction, plan.ToVersion = "up", version
	plan.Batches = append(plan.Batches, Batch{true, ops})
	return plan, nil
}
