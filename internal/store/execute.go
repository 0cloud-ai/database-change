package store

import (
	"context"
	"fmt"
	"time"

	"github.com/0cloud-ai/database-change/internal/database"
	"github.com/0cloud-ai/database-change/internal/source"
)

func (db DB) applySQL(ctx context.Context, q Queryer, script source.Script) error {
	guard, guarded := db.driver.(database.StatementGuard)
	for i, stmt := range script.Statements {
		effect := script.Effects[i]
		if guarded {
			if err := guard.CheckStatement(ctx, q, stmt); err != nil {
				return fmt.Errorf("%s:%d: %w", script.Path, stmt.Line, err)
			}
		}
		if effect != nil {
			if err := db.checkDML(ctx, q, effect); err != nil {
				return fmt.Errorf("%s:%d: %w", script.Path, stmt.Line, err)
			}
		}
		res, err := q.ExecContext(ctx, stmt.SQL)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", script.Path, stmt.Line, err)
		}
		if effect != nil {
			count, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if count != 1 {
				return fmt.Errorf("%s:%d: expected one affected row, got %d", script.Path, stmt.Line, count)
			}
		}
	}
	return nil
}

func (db DB) apply(ctx context.Context, q Queryer, id, direction string, c source.Change) error {
	script := c.Up
	if direction == "down" {
		script = c.Down
	}
	if err := db.applySQL(ctx, q, script); err != nil {
		return err
	}
	return db.record(ctx, q, id, direction, c)
}

func (db DB) applyMySQL(ctx context.Context, s session, id, direction string, c source.Change) error {
	script := c.Up
	if direction == "down" {
		script = c.Down
	}
	if script.Effects[0] != nil {
		return s.tx(ctx, func(tx Queryer) error { return db.apply(ctx, tx, id, direction, c) })
	}
	_, _, _, j := db.names()
	if err := s.tx(ctx, func(tx Queryer) error {
		_, err := db.exec(ctx, tx, "INSERT INTO "+j+"(group_id,version,direction,up_sha,down_sha) VALUES(?,?,?,?,?)", id, c.Version, direction, c.Up.SHA, c.Down.SHA)
		return err
	}); err != nil {
		return err
	}
	if err := db.applySQL(ctx, s.conn, script); err != nil {
		return fmt.Errorf("MySQL migration %d interrupted; inspect and run repair: %w", c.Version, err)
	}
	return s.tx(ctx, func(tx Queryer) error {
		if err := db.record(ctx, tx, id, direction, c); err != nil {
			return err
		}
		_, err := db.exec(ctx, tx, "DELETE FROM "+j+" WHERE group_id=?", id)
		return err
	})
}

func (db DB) Run(ctx context.Context, g *source.Group, direction string, steps int, wait time.Duration) error {
	return db.run(ctx, g, wait, func(ctx context.Context, q Queryer, state State) (Selection, error) {
		changes, err := db.Plan(ctx, q, g, state, direction, steps)
		return Selection{Direction: direction, Changes: changes}, err
	})
}

func (db DB) Migrate(ctx context.Context, g *source.Group, target *int64, wait time.Duration) error {
	return db.run(ctx, g, wait, func(ctx context.Context, q Queryer, state State) (Selection, error) {
		return db.PlanTo(ctx, q, g, state, target)
	})
}

func (db DB) run(ctx context.Context, g *source.Group, wait time.Duration, plan func(context.Context, Queryer, State) (Selection, error)) error {
	return db.withWrite(ctx, g.ID, wait, func(s session) error {
		execute := func(q Queryer, perVersion bool) error {
			state, err := db.State(ctx, q, g.ID)
			if err != nil {
				return err
			}
			selected, err := plan(ctx, q, state)
			if err != nil || len(selected.Changes) == 0 {
				return err
			}
			direction := selected.Direction
			if direction == "up" {
				claim := func(scope Queryer) error { return db.claim(ctx, scope, g, 0) }
				if perVersion {
					err = s.tx(ctx, claim)
				} else {
					err = claim(q)
				}
				if err != nil {
					return err
				}
			}
			for _, c := range selected.Changes {
				switch {
				case db.driver.Mode() == database.JournaledDDL:
					err = db.applyMySQL(ctx, s, g.ID, direction, c)
				case perVersion:
					err = s.tx(ctx, func(tx Queryer) error { return db.apply(ctx, tx, g.ID, direction, c) })
				default:
					err = db.apply(ctx, q, g.ID, direction, c)
				}
				if err != nil {
					return fmt.Errorf("group %s %s %d: %w", g.ID, direction, c.Version, err)
				}
			}
			return nil
		}
		if db.driver.Mode() == database.AtomicBatch {
			return s.tx(ctx, func(tx Queryer) error { return execute(tx, false) })
		}
		return execute(s.conn, true)
	})
}
