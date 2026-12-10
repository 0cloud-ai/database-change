package dbchange

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/0cloud-ai/database-change/internal/source"
	"github.com/0cloud-ai/database-change/internal/store"
)

// ExportOptions selects migrations for an external executor.
type ExportOptions struct {
	Direction Direction
	Steps     int
	// FromVersion supplies a single group's checkpoint instead of reading the database.
	FromVersion *int64
	// ToVersion selects an explicit target for Automatic or an exact rollback for Downward.
	ToVersion *int64
}

// SQLPlan describes an ordered migration range without executing it.
type SQLPlan struct {
	FormatVersion int            `json:"format_version"`
	Group         string         `json:"group"`
	Dialect       Dialect        `json:"dialect"`
	Direction     Direction      `json:"direction"`
	FromVersion   int64          `json:"from_version"`
	ToVersion     int64          `json:"to_version"`
	Migrations    []SQLMigration `json:"migrations"`
}

type SQLMigration struct {
	Version    int64          `json:"version"`
	Name       string         `json:"name"`
	File       string         `json:"file"`
	SHA256     string         `json:"sha256"`
	SQL        string         `json:"sql"`
	Statements []SQLStatement `json:"statements"`
}

type SQLStatement struct {
	SQL                  string `json:"sql"`
	ExpectedAffectedRows int    `json:"expected_affected_rows,omitempty"`
}

// ExportPlans validates the source and exports SQL using either a supplied
// checkpoint or a read-only snapshot of dbchange's migration history.
func ExportPlans(ctx context.Context, opts ExportOptions, runners ...*Runner) ([]SQLPlan, error) {
	switch opts.Direction {
	case Upward:
		if opts.Steps < 0 || opts.ToVersion != nil {
			return nil, errors.New("up accepts only a positive step limit or zero for all pending migrations")
		}
	case Downward:
		if (opts.ToVersion == nil && opts.Steps < 1) ||
			(opts.ToVersion != nil && (opts.Steps != 0 || *opts.ToVersion < 0)) {
			return nil, errors.New("down requires positive steps or a non-negative target version")
		}
	case Automatic:
		if opts.Steps != 0 || (opts.ToVersion != nil && *opts.ToVersion < 0) {
			return nil, errors.New("automatic migration accepts a non-negative target version and no step limit")
		}
		if opts.ToVersion != nil && len(runners) != 1 {
			return nil, errors.New("an explicit target requires a single group")
		}
	default:
		return nil, errors.New("direction must be up, down, or auto")
	}
	if opts.FromVersion != nil {
		if len(runners) != 1 {
			return nil, errors.New("an external checkpoint requires a single group")
		}
		if *opts.FromVersion < 0 {
			return nil, errors.New("checkpoint must be non-negative")
		}
		g, err := runners[0].load(ctx)
		if err != nil {
			return nil, err
		}
		p, err := exportFromSource(g, opts)
		if err != nil {
			return nil, fmt.Errorf("group %s: %w", g.ID, err)
		}
		return []SQLPlan{p}, nil
	}

	db, err := shared(runners)
	if err != nil {
		return nil, err
	}
	groups, err := loadBatch(ctx, runners)
	if err != nil {
		return nil, err
	}
	out := make([]SQLPlan, 0, len(groups))
	err = db.Read(ctx, func(tx store.Queryer) error {
		for _, g := range groups {
			p, err := exportFromDatabase(ctx, db, tx, g, opts)
			if err != nil {
				return fmt.Errorf("group %s: %w", g.ID, err)
			}
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func exportFromSource(g *source.Group, opts ExportOptions) (SQLPlan, error) {
	from := *opts.FromVersion
	applied, err := store.VersionPrefix(g.Changes, from)
	if err != nil {
		return SQLPlan{}, err
	}
	if opts.Direction == Automatic {
		return exportTargetFromSource(g, applied, from, opts.ToVersion)
	}
	steps := opts.Steps
	if opts.ToVersion != nil {
		target, err := store.VersionPrefix(g.Changes, *opts.ToVersion)
		if err != nil {
			return SQLPlan{}, err
		}
		if target > applied {
			return SQLPlan{}, errors.New("rollback target is later than the checkpoint")
		}
		steps = applied - target
		if steps == 0 {
			return makeSQLPlan(g, opts.Direction, from, from, nil)
		}
	}
	selected, err := store.SelectChanges(g.Changes, applied, 0, string(opts.Direction), steps)
	if err != nil {
		return SQLPlan{}, err
	}
	var to int64
	if opts.Direction == Downward && applied > len(selected) {
		to = g.Changes[applied-len(selected)-1].Version
	}
	return makeSQLPlan(g, opts.Direction, from, to, selected)
}

func exportTargetFromSource(g *source.Group, applied int, from int64, target *int64) (SQLPlan, error) {
	to, err := store.TargetVersion(g.Changes, from, target)
	if err != nil {
		return SQLPlan{}, err
	}
	end, err := store.VersionPrefix(g.Changes, to)
	if err != nil {
		return SQLPlan{}, err
	}
	if end == applied {
		return makeSQLPlan(g, NoChange, from, to, nil)
	}
	direction, steps := Upward, end-applied
	if end < applied {
		direction, steps = Downward, applied-end
	}
	selected, err := store.SelectChanges(g.Changes, applied, 0, string(direction), steps)
	if err != nil {
		return SQLPlan{}, err
	}
	return makeSQLPlan(g, direction, from, to, selected)
}

func exportFromDatabase(ctx context.Context, db store.DB, tx store.Queryer, g *source.Group, opts ExportOptions) (SQLPlan, error) {
	state, err := db.State(ctx, tx, g.ID)
	if err != nil {
		return SQLPlan{}, err
	}
	from := state.Checkpoint()
	if opts.Direction == Automatic {
		selected, err := db.PlanTo(ctx, tx, g, state, opts.ToVersion)
		if err != nil {
			return SQLPlan{}, err
		}
		return makeSQLPlan(g, Direction(selected.Direction), from, selected.Target, selected.Changes)
	}
	var to int64
	applied := len(state.Applied)
	var selected []source.Change
	if opts.ToVersion != nil {
		to = *opts.ToVersion
		selected, err = db.PlanDownTo(ctx, tx, g, state, to)
	} else {
		selected, err = db.Plan(ctx, tx, g, state, string(opts.Direction), opts.Steps)
		if opts.Direction == Downward && applied > len(selected) {
			to = state.Applied[applied-len(selected)-1].Version
		}
	}
	if err != nil {
		return SQLPlan{}, err
	}
	return makeSQLPlan(g, opts.Direction, from, to, selected)
}

func makeSQLPlan(g *source.Group, direction Direction, from, to int64, selected []source.Change) (SQLPlan, error) {
	if direction == Upward {
		to = from
		if len(selected) != 0 {
			to = selected[len(selected)-1].Version
		}
	}
	p := SQLPlan{
		FormatVersion: 1, Group: g.ID, Dialect: g.Dialect, Direction: direction,
		FromVersion: from, ToVersion: to, Migrations: make([]SQLMigration, 0, len(selected)),
	}
	for _, c := range selected {
		script := c.Up
		if direction == Downward {
			script = c.Down
		}
		if !utf8.ValidString(script.Text) {
			return SQLPlan{}, fmt.Errorf("%s must be UTF-8 to export JSON", script.Path)
		}
		m := SQLMigration{
			Version: c.Version, Name: c.Name, File: script.Path, SHA256: script.SHA, SQL: script.Text,
			Statements: make([]SQLStatement, 0, len(script.Statements)),
		}
		for i, stmt := range script.Statements {
			s := SQLStatement{SQL: stmt.SQL}
			if script.Effects[i] != nil {
				s.ExpectedAffectedRows = 1
			}
			m.Statements = append(m.Statements, s)
		}
		p.Migrations = append(p.Migrations, m)
	}
	return p, nil
}
