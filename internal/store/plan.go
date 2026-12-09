package store

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/0cloud-ai/database-change/internal/source"
)

func (db DB) Plan(ctx context.Context, q Queryer, g *source.Group, state State, direction string, steps int) ([]source.Change, error) {
	if err := checkPlanHistory(state, g); err != nil {
		return nil, err
	}
	if err := db.checkOwners(ctx, q, g, false); err != nil {
		return nil, err
	}
	return selectChanges(g, state, direction, steps)
}

func checkPlanHistory(state State, g *source.Group) error {
	if state.Journal != nil {
		return fmt.Errorf("MySQL migration %d has unresolved DDL; run repair", state.Journal.Version)
	}
	return checkHistory(state, g, false)
}

// selectChanges operates on an already verified history prefix.
func selectChanges(g *source.Group, state State, direction string, steps int) ([]source.Change, error) {
	applied := len(state.Applied)
	switch direction {
	case "up":
		if steps < 0 {
			return nil, errors.New("steps must be positive")
		}
		end := len(g.Changes)
		if steps > 0 && steps < end-applied {
			end = applied + steps
		}
		return g.Changes[applied:end], nil
	case "down":
		if steps < 1 || steps > applied {
			return nil, errors.New("rollback steps exceed applied versions or are not positive")
		}
		start := applied - steps
		if state.Baseline != 0 && (start == 0 || g.Changes[start-1].Version < state.Baseline) {
			return nil, fmt.Errorf("rollback would cross adoption baseline %d", state.Baseline)
		}
		changes := slices.Clone(g.Changes[start:applied])
		slices.Reverse(changes)
		return changes, nil
	default:
		return nil, errors.New("direction must be up or down")
	}
}
