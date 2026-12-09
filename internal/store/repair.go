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
	if db.driver.Mode() != database.JournaledDDL {
		return errors.New("repair only applies to interrupted MySQL DDL")
	}
	return db.withWrite(ctx, g.ID, wait, func(s session) error {
		return s.tx(ctx, func(q Queryer) error {
			state, err := db.State(ctx, q, g.ID)
			if err != nil || state.Journal == nil {
				return err
			}
			if err := checkHistory(state, g, false); err != nil {
				return err
			}
			journal := state.Journal
			i := slices.IndexFunc(g.Changes, func(c source.Change) bool { return c.Version == journal.Version })
			if i < 0 || g.Changes[i].Up.SHA != journal.UpSHA || g.Changes[i].Down.SHA != journal.DownSHA {
				return errors.New("interrupted migration source differs from journal")
			}
			if journal.Direction != "up" && journal.Direction != "down" ||
				journal.Direction == "up" && i != len(state.Applied) ||
				journal.Direction == "down" && i != len(state.Applied)-1 {
				return errors.New("journal is inconsistent with migration history")
			}
			c := g.Changes[i]
			pre, post := model.Schema{}, c.After
			if i > 0 {
				pre = g.Changes[i-1].After
			}
			if journal.Direction == "down" {
				pre, post = post, pre
			}
			actual, err := db.Inspect(ctx, q, g.Owned, false)
			if err != nil {
				return err
			}
			before, after := matchesMySQLSchema(actual, pre), matchesMySQLSchema(actual, post)
			if before == after {
				return errors.New("actual database is between journal states or ambiguous; restore either schema state before repair")
			}
			if after {
				if err := db.record(ctx, q, g.ID, journal.Direction, c); err != nil {
					return err
				}
			}
			_, _, _, j := db.names()
			_, err = db.exec(ctx, q, "DELETE FROM "+j+" WHERE group_id=?", g.ID)
			return err
		})
	})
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
