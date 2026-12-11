package dbchange

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/0cloud-ai/database-change/internal/source"
	"github.com/0cloud-ai/database-change/internal/store"
)

func shared(runners []*Runner) (store.DB, error) {
	if len(runners) == 0 {
		return store.DB{}, errors.New("select at least one group")
	}
	db := runners[0].db
	for _, r := range runners[1:] {
		if r.db.SQL != db.SQL || r.db.Dialect != db.Dialect {
			return store.DB{}, errors.New("online batch groups must use the same database connection and dialect")
		}
	}
	return db, nil
}

func loadBatch(ctx context.Context, runners []*Runner) ([]*source.Group, error) {
	var problems []error
	groups := make([]*source.Group, 0, len(runners))
	owners := map[Dialect]map[Name]string{}
	for _, r := range runners {
		g, err := r.load(ctx)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		groups = append(groups, g)
		if owners[g.Dialect] == nil {
			owners[g.Dialect] = map[Name]string{}
		}
		for _, n := range g.Owned {
			if prev, ok := owners[g.Dialect][n]; ok {
				problems = append(problems, fmt.Errorf("table %s appears in both %s and %s", n, prev, g.ID))
			}
			owners[g.Dialect][n] = g.ID
		}
	}
	return groups, errors.Join(problems...)
}

func ValidateAll(ctx context.Context, runners ...*Runner) error {
	// Offline groups can be deployed to different databases, so overlap across
	// directories is checked only when planning against one database.
	var problems []error
	for _, r := range runners {
		problems = append(problems, r.Validate(ctx))
	}
	return errors.Join(problems...)
}

// MigrateAll brings each group to the latest local version or one group to an explicit target.
func MigrateAll(ctx context.Context, target *int64, runners ...*Runner) error {
	_, err := ExecuteCommand(ctx, Command{Action: "migrate", Target: target}, runners...)
	return err
}

func Plans(ctx context.Context, direction Direction, steps int, runners ...*Runner) ([]Plan, error) {
	db, err := shared(runners)
	if err != nil {
		return nil, err
	}
	groups, err := loadBatch(ctx, runners)
	if err != nil {
		return nil, err
	}
	out := make([]Plan, 0, len(groups))
	err = db.Read(ctx, func(tx store.Queryer) error {
		var problems []error
		for _, g := range groups {
			state, err := db.State(ctx, tx, g.ID)
			if err != nil {
				return err
			}
			selected, err := db.Plan(ctx, tx, g, state, string(direction), steps)
			if err != nil {
				problems = append(problems, fmt.Errorf("group %s: %w", g.ID, err))
				continue
			}
			p := Plan{Group: g.ID, Direction: direction, Versions: []Version{}}
			for _, c := range selected {
				p.Versions = append(p.Versions, Version{c.Version, c.Name})
			}
			out = append(out, p)
		}
		return errors.Join(problems...)
	})
	return out, err
}

func Statuses(ctx context.Context, runners ...*Runner) ([]Status, error) {
	return statuses(ctx, "", runners...)
}

// TableStatus returns the migration checkpoint for the group that owns a table.
func TableStatus(ctx context.Context, table string, runners ...*Runner) (Status, error) {
	if table == "" {
		return Status{}, errors.New("table name is required")
	}
	list, err := statuses(ctx, table, runners...)
	if err != nil {
		return Status{}, err
	}
	return list[0], nil
}

func statuses(ctx context.Context, table string, runners ...*Runner) ([]Status, error) {
	db, err := shared(runners)
	if err != nil {
		return nil, err
	}
	groups, err := loadBatch(ctx, runners)
	if err != nil {
		return nil, err
	}
	out := make([]Status, 0, len(groups))
	err = db.Read(ctx, func(tx store.Queryer) error {
		var owner string
		var name Name
		if table != "" {
			name, err = db.Dialect.Name(strings.Split(table, ".")...)
			if err != nil {
				return err
			}
			owner, err = db.TableOwner(ctx, tx, name)
			if err != nil {
				return err
			}
		}
		for _, g := range groups {
			if owner != "" && owner != g.ID {
				continue
			}
			state, err := db.State(ctx, tx, g.ID)
			if err != nil {
				return err
			}
			s := Status{State: state, Checkpoint: state.Checkpoint(), Pending: []Version{}}
			selected, err := db.Plan(ctx, tx, g, state, "up", 0)
			if table != "" {
				s.Table = name.String()
			}
			if err != nil {
				s.Mismatch = err.Error()
			}
			for _, c := range selected {
				s.Pending = append(s.Pending, Version{c.Version, c.Name})
			}
			out = append(out, s)
		}
		if table != "" && len(out) == 0 {
			return fmt.Errorf("table %s belongs to group %s outside the selected directory", name, owner)
		}
		return nil
	})
	return out, err
}
