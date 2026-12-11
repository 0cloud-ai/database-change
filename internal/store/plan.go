package store

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/0cloud-ai/database-change/internal/source"
)

func (db DB) Plan(ctx context.Context, q Queryer, g *source.Group, state State, direction string, steps int) ([]source.Change, error) {
	if err := db.checkPlan(ctx, q, g, state); err != nil {
		return nil, err
	}
	return SelectChanges(g.Changes, len(state.Applied), state.Baseline, direction, steps)
}

func (db DB) checkPlan(ctx context.Context, q Queryer, g *source.Group, state State) error {
	if err := checkPlanHistory(state, g); err != nil {
		return err
	}
	return db.checkOwners(ctx, q, g, false)
}

type Selection struct {
	Direction string
	Target    int64
	Changes   []source.Change
}

// TargetVersion resolves an explicit version or the latest version in the source.
// An empty source cannot implicitly roll a populated group all the way back.
func TargetVersion(changes []source.Change, from int64, requested *int64) (int64, error) {
	if requested != nil {
		return *requested, nil
	}
	if len(changes) != 0 {
		return changes[len(changes)-1].Version, nil
	}
	if from != 0 {
		return 0, errors.New("no local changes for an applied group; specify --to 0 to roll back to zero")
	}
	return 0, nil
}

// VersionPrefix finds the number of changes through a version, including it.
func VersionPrefix(changes []source.Change, version int64) (int, error) {
	if version == 0 {
		return 0, nil
	}
	idx := slices.IndexFunc(changes, func(c source.Change) bool { return c.Version == version })
	if idx < 0 {
		return 0, fmt.Errorf("version %d is missing from local changes", version)
	}
	return idx + 1, nil
}

// PlanTo chooses the direction using the checkpoint observed by the caller's transaction.
func (db DB) PlanTo(ctx context.Context, q Queryer, g *source.Group, state State, requested *int64) (Selection, error) {
	from := state.Checkpoint()
	to, err := TargetVersion(g.Changes, from, requested)
	if err != nil {
		return Selection{}, err
	}
	end, err := VersionPrefix(g.Changes, to)
	if err != nil {
		return Selection{}, err
	}
	if to < from {
		changes, err := db.PlanDownTo(ctx, q, g, state, to)
		return Selection{Direction: "down", Target: to, Changes: changes}, err
	}
	if err := db.checkPlan(ctx, q, g, state); err != nil {
		return Selection{}, err
	}
	if from == to {
		return Selection{Direction: "none", Target: to}, nil
	}
	return Selection{Direction: "up", Target: to, Changes: g.Changes[len(state.Applied):end]}, nil
}

func checkPlanHistory(state State, g *source.Group) error {
	if state.Journal != nil {
		return fmt.Errorf("MySQL migration %d has unresolved DDL; run exec repair", state.Journal.Version)
	}
	return checkHistory(state, g, false)
}

// SelectChanges operates on an already verified history prefix.
func SelectChanges(all []source.Change, applied int, baseline int64, direction string, steps int) ([]source.Change, error) {
	switch direction {
	case "up":
		if steps < 0 {
			return nil, errors.New("steps must be positive")
		}
		end := len(all)
		if steps > 0 && steps < end-applied {
			end = applied + steps
		}
		return all[applied:end], nil
	case "down":
		if steps < 1 || steps > applied {
			return nil, errors.New("rollback steps exceed applied versions or are not positive")
		}
		start := applied - steps
		if baseline != 0 && (start == 0 || all[start-1].Version < baseline) {
			return nil, fmt.Errorf("rollback would cross adoption baseline %d", baseline)
		}
		changes := slices.Clone(all[start:applied])
		slices.Reverse(changes)
		return changes, nil
	default:
		return nil, errors.New("direction must be up or down")
	}
}
