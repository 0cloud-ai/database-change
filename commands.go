package dbchange

import (
	"context"
	"fmt"
	"strings"

	"github.com/0cloud-ai/database-change/internal/source"
	"github.com/0cloud-ai/database-change/internal/store"
)

type Command = store.Command

type ExecutionPlan struct {
	FormatVersion int               `json:"format_version"`
	Action        string            `json:"action"`
	Dialect       Dialect           `json:"dialect"`
	Bootstrap     []store.Batch     `json:"bootstrap"`
	Groups        []store.GroupPlan `json:"groups"`
}

type GroupResult struct {
	Group       string `json:"group"`
	Direction   string `json:"direction"`
	FromVersion int64  `json:"from_version"`
	ToVersion   int64  `json:"to_version"`
}

// PlanCommand reads the database and builds the operations used by ExecuteCommand.
func PlanCommand(ctx context.Context, cmd Command, runners ...*Runner) (ExecutionPlan, error) {
	db, groups, err := commandGroups(ctx, cmd, runners)
	if err != nil {
		return ExecutionPlan{}, err
	}
	return planCommand(ctx, db, groups, cmd)
}

func planCommand(ctx context.Context, db store.DB, groups []*source.Group, cmd Command) (ExecutionPlan, error) {
	p := ExecutionPlan{
		FormatVersion: 1, Action: cmd.Action, Dialect: db.Dialect,
		Bootstrap: []store.Batch{}, Groups: make([]store.GroupPlan, 0, len(groups)),
	}
	err := db.Read(ctx, func(q store.Queryer) error {
		bootstrap, err := db.BootstrapOperations(ctx, q)
		if err != nil {
			return err
		}
		if len(bootstrap) != 0 {
			p.Bootstrap = append(p.Bootstrap, store.Batch{Transactional: db.Dialect != MySQL, Operations: bootstrap})
		}
		for _, g := range groups {
			group, err := db.PlanCommand(ctx, q, g, cmd)
			if err != nil {
				return fmt.Errorf("group %s: %w", g.ID, err)
			}
			p.Groups = append(p.Groups, group)
		}
		return nil
	})
	return p, err
}

// ExecuteCommand plans again under the database lock before applying each group.
func ExecuteCommand(ctx context.Context, cmd Command, runners ...*Runner) ([]GroupResult, error) {
	db, groups, err := commandGroups(ctx, cmd, runners)
	if err != nil {
		return nil, err
	}
	if len(groups) > 1 {
		if _, err := planCommand(ctx, db, groups, cmd); err != nil {
			return nil, err
		}
	}
	results := make([]GroupResult, 0, len(groups))
	for i, g := range groups {
		plan, err := db.Execute(ctx, g, cmd, runners[i].opts.LockTimeout)
		if err != nil {
			if i+1 == len(groups) {
				return results, fmt.Errorf("group %s: %w", g.ID, err)
			}
			var remaining []string
			for _, next := range groups[i+1:] {
				remaining = append(remaining, next.ID)
			}
			return results, fmt.Errorf("group %s: %w\nunstarted: %s", g.ID, err, strings.Join(remaining, ", "))
		}
		results = append(results, GroupResult{g.ID, plan.Direction, plan.FromVersion, plan.ToVersion})
	}
	return results, nil
}

func commandGroups(ctx context.Context, cmd Command, runners []*Runner) (store.DB, []*source.Group, error) {
	if err := cmd.Validate(len(runners)); err != nil {
		return store.DB{}, nil, err
	}
	db, err := shared(runners)
	if err != nil {
		return store.DB{}, nil, err
	}
	groups, err := loadBatch(ctx, runners)
	return db, groups, err
}
