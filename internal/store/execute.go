package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/0cloud-ai/database-change/internal/database"
	"github.com/0cloud-ai/database-change/internal/source"
)

type Command struct {
	Action  string
	Steps   int
	Target  *int64
	Version int64
}

func (c Command) Validate(groupCount int) error {
	if groupCount < 1 {
		return errors.New("select at least one group")
	}
	if groupCount != 1 && (c.Target != nil || c.Action == "down" || c.Action == "repair" || c.Action == "adopt") {
		return errors.New("this operation requires a single group directory")
	}
	if c.Target != nil && *c.Target < 0 {
		return errors.New("target version must be non-negative")
	}
	if c.Steps < 0 || c.Version < 0 {
		return errors.New("steps and version must be non-negative")
	}
	switch c.Action {
	case "migrate", "up", "down", "repair", "adopt":
	default:
		return fmt.Errorf("unknown operation %q", c.Action)
	}
	switch {
	case c.Action != "adopt" && c.Version != 0, c.Action == "adopt" && c.Version == 0:
		return errors.New("adopt requires a positive version")
	case c.Target != nil && c.Action != "down" && c.Action != "migrate":
		return errors.New("only down and migrate accept a target")
	case c.Steps != 0 && c.Action != "up" && c.Action != "down":
		return errors.New("only up and down accept steps")
	case c.Action == "down" && (c.Steps == 0) == (c.Target == nil):
		return errors.New("down requires exactly one of --steps or --to")
	}
	return nil
}

type GroupPlan struct {
	Group       string  `json:"group"`
	Direction   string  `json:"direction"`
	FromVersion int64   `json:"from_version"`
	ToVersion   int64   `json:"to_version"`
	State       State   `json:"history_before"`
	Batches     []Batch `json:"batches"`
}

func (db DB) PlanCommand(ctx context.Context, q Queryer, g *source.Group, cmd Command) (GroupPlan, error) {
	return db.planCommand(ctx, q, g, cmd, false)
}

func (db DB) planCommand(ctx context.Context, q Queryer, g *source.Group, cmd Command, writing bool) (GroupPlan, error) {
	state, err := db.State(ctx, q, g.ID)
	if err != nil {
		return GroupPlan{}, err
	}
	from := state.Checkpoint()
	p := GroupPlan{Group: g.ID, Direction: "none", FromVersion: from, ToVersion: from, State: state, Batches: []Batch{}}
	switch cmd.Action {
	case "adopt":
		return db.planAdopt(ctx, q, g, p, cmd.Version, writing)
	case "repair":
		return db.planRepair(ctx, q, g, p)
	}
	var selected Selection
	switch {
	case cmd.Action == "migrate":
		selected, err = db.PlanTo(ctx, q, g, state, cmd.Target)
	case cmd.Action == "down" && cmd.Target != nil:
		selected.Direction, selected.Target = "down", *cmd.Target
		selected.Changes, err = db.PlanDownTo(ctx, q, g, state, *cmd.Target)
	default:
		selected.Direction, selected.Target = cmd.Action, from
		selected.Changes, err = db.Plan(ctx, q, g, state, cmd.Action, cmd.Steps)
		if n := len(selected.Changes); n != 0 {
			if cmd.Action == "up" {
				selected.Target = selected.Changes[n-1].Version
			} else if end := len(state.Applied) - n; end > 0 {
				selected.Target = state.Applied[end-1].Version
			} else {
				selected.Target = 0
			}
		}
	}
	if err != nil {
		return GroupPlan{}, err
	}
	if len(selected.Changes) != 0 {
		p.Direction, p.ToVersion = selected.Direction, selected.Target
	}
	p.Batches, err = db.migrationBatches(g, selected)
	return p, err
}

// Execute selects and applies a command under the normal database locks.
func (db DB) Execute(ctx context.Context, g *source.Group, cmd Command, wait time.Duration) (GroupPlan, error) {
	if err := cmd.Validate(1); err != nil {
		return GroupPlan{}, err
	}
	if cmd.Action == "repair" && db.driver.Mode() != database.JournaledDDL {
		return GroupPlan{}, errors.New("repair only applies to interrupted MySQL DDL")
	}
	var plan GroupPlan
	err := db.withWrite(ctx, g.ID, wait, func(s session) error {
		if db.driver.Mode() == database.AtomicBatch || cmd.Action == "repair" || cmd.Action == "adopt" {
			return s.tx(ctx, func(q Queryer) error {
				var err error
				plan, err = db.planCommand(ctx, q, g, cmd, true)
				if err != nil {
					return err
				}
				for _, batch := range plan.Batches {
					if err := db.applyOperations(ctx, q, batch.Operations, plan.Direction); err != nil {
						return err
					}
				}
				return nil
			})
		}

		var err error
		plan, err = db.planCommand(ctx, s.conn, g, cmd, true)
		if err != nil {
			return err
		}
		for _, batch := range plan.Batches {
			apply := func(q Queryer) error { return db.applyOperations(ctx, q, batch.Operations, plan.Direction) }
			if batch.Transactional {
				err = s.tx(ctx, apply)
			} else {
				err = apply(s.conn)
			}
			if err != nil {
				if !batch.Transactional {
					return fmt.Errorf("MySQL migration %d interrupted; inspect and run exec repair: %w", batch.Operations[0].Version, err)
				}
				return err
			}
		}
		return nil
	})
	return plan, err
}

func (db DB) Run(ctx context.Context, g *source.Group, direction string, steps int, wait time.Duration) error {
	_, err := db.Execute(ctx, g, Command{Action: direction, Steps: steps}, wait)
	return err
}
