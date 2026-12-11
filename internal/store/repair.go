package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/0cloud-ai/database-change/internal/database"
	"github.com/0cloud-ai/database-change/internal/model"
	"github.com/0cloud-ai/database-change/internal/source"
)

func (db DB) Repair(ctx context.Context, g *source.Group, wait time.Duration) error {
	_, err := db.Execute(ctx, g, Command{Action: "repair"}, wait)
	return err
}

func (db DB) planRepair(ctx context.Context, q Queryer, g *source.Group, plan GroupPlan) (GroupPlan, error) {
	if db.driver.Mode() != database.JournaledDDL {
		return plan, errors.New("repair only applies to interrupted MySQL DDL")
	}
	state := plan.State
	if state.Journal == nil {
		return plan, nil
	}
	if err := checkHistory(state, g, false); err != nil {
		return plan, err
	}
	journal := state.Journal
	i := slices.IndexFunc(g.Changes, func(c source.Change) bool { return c.Version == journal.Version })
	if i < 0 || g.Changes[i].Up.SHA != journal.UpSHA || g.Changes[i].Down.SHA != journal.DownSHA {
		return plan, errors.New("interrupted migration source differs from journal")
	}
	if journal.Direction != "up" && journal.Direction != "down" ||
		journal.Direction == "up" && i != len(state.Applied) ||
		journal.Direction == "down" && i != len(state.Applied)-1 {
		return plan, errors.New("journal is inconsistent with migration history")
	}
	c := g.Changes[i]
	pre, post := model.Schema{}, c.After
	var priorVersion int64
	if i > 0 {
		priorVersion, pre = g.Changes[i-1].Version, g.Changes[i-1].After
	}
	if journal.Direction == "down" {
		pre, post = post, pre
	}
	actual, err := db.Inspect(ctx, q, g.Owned, false)
	if err != nil {
		return plan, err
	}
	before, after := matchesMySQLSchema(actual, pre), matchesMySQLSchema(actual, post)
	if before == after {
		return plan, errors.New("actual database is between journal states or ambiguous; restore either schema state before repair")
	}
	var ops []Operation
	if after {
		plan.Direction, plan.ToVersion = journal.Direction, c.Version
		if journal.Direction == "down" {
			plan.ToVersion = priorVersion
		}
		ops = append(ops, db.historyOperation(g.ID, journal.Direction, c))
	}
	plan.Batches = append(plan.Batches, Batch{true, append(ops, db.clearJournal(g.ID))})
	return plan, nil
}

// Unspecified MySQL table charset/collation inherit database defaults.
func matchesMySQLSchema(actual, expected model.Schema) bool {
	actual = actual.Clone()
	for name, table := range expected {
		if table.Options == "" && actual[name] != nil {
			actual[name].Options = ""
		}
	}
	return actual.Diff(expected) == nil
}
