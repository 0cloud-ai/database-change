// Package dbchange validates and runs versioned SQL migrations by table group.
package dbchange

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/0cloud-ai/database-change/internal/model"
	"github.com/0cloud-ai/database-change/internal/source"
	"github.com/0cloud-ai/database-change/internal/store"
)

type Dialect = model.Dialect

const (
	Postgres = model.Postgres
	MySQL    = model.MySQL
	SQLite   = model.SQLite
)

type Table = model.Table
type Name = model.Name

type Options struct {
	Dir         string
	LockTimeout time.Duration
}

type Runner struct {
	files fs.FS
	opts  Options
	db    store.DB
}

func New(files fs.FS, db *sql.DB, opts Options) (*Runner, error) {
	if files == nil || !fs.ValidPath(opts.Dir) || !model.Identifier(path.Base(opts.Dir)) {
		return nil, errors.New("provide a file system and the relative path of a named migration group")
	}
	d, err := source.Dialect(files, opts.Dir)
	if err != nil {
		return nil, err
	}
	if opts.LockTimeout < 0 {
		return nil, errors.New("lock timeout must be positive")
	}
	if opts.LockTimeout == 0 {
		opts.LockTimeout = 30 * time.Second
	}
	return &Runner{files, opts, store.DB{SQL: db, Dialect: d}}, nil
}

// Open connects the selected dialect using a deployment-provided DATABASE_URL.
func Open(dialect Dialect, dsn string) (*sql.DB, error) { return store.Open(dialect, dsn) }

func (r *Runner) load(ctx context.Context) (*source.Group, error) {
	g, err := source.Load(ctx, r.files, r.opts.Dir)
	if err != nil {
		return nil, fmt.Errorf("group %s: %w", r.opts.Dir, err)
	}
	if g.Dialect != r.db.Dialect {
		return nil, errors.New("group SQL dialect changed after the runner was constructed")
	}
	return g, nil
}

func (r *Runner) Validate(ctx context.Context) error {
	_, err := r.load(ctx)
	return err
}

type Schema struct {
	Group   string   `json:"group"`
	Dialect Dialect  `json:"dialect"`
	Tables  []*Table `json:"tables"`
}

func (r *Runner) Schema(ctx context.Context) (Schema, error) {
	if err := ctx.Err(); err != nil {
		return Schema{}, err
	}
	s, err := source.Snapshot(r.files, r.opts.Dir, r.db.Dialect)
	if err != nil {
		return Schema{}, err
	}
	return Schema{path.Base(r.opts.Dir), r.db.Dialect, s.Tables()}, nil
}

type Direction string

const (
	Upward   Direction = "up"
	Downward Direction = "down"
)

type Version struct {
	Version int64  `json:"version"`
	Name    string `json:"name"`
}

type Status struct {
	store.State
	Checkpoint int64     `json:"checkpoint"`
	Pending    []Version `json:"pending"`
	Mismatch   string    `json:"mismatch,omitempty"`
}

type Plan struct {
	Group     string    `json:"group"`
	Direction Direction `json:"direction"`
	Versions  []Version `json:"versions"`
}

func (r *Runner) Status(ctx context.Context) (Status, error) {
	list, err := Statuses(ctx, r)
	if err != nil {
		return Status{}, err
	}
	return list[0], nil
}

func (r *Runner) Plan(ctx context.Context, direction Direction, steps int) (Plan, error) {
	list, err := Plans(ctx, direction, steps, r)
	if err != nil {
		return Plan{}, err
	}
	return list[0], nil
}

func (r *Runner) Up(ctx context.Context, steps int) error   { return r.run(ctx, Upward, steps) }
func (r *Runner) Down(ctx context.Context, steps int) error { return r.run(ctx, Downward, steps) }

func (r *Runner) run(ctx context.Context, direction Direction, steps int) error {
	g, err := r.load(ctx)
	if err != nil {
		return err
	}
	return r.db.Run(ctx, g, string(direction), steps, r.opts.LockTimeout)
}

func (r *Runner) DownTo(ctx context.Context, version int64) error {
	g, err := r.load(ctx)
	if err != nil {
		return err
	}
	return r.db.DownTo(ctx, g, version, r.opts.LockTimeout)
}

func (r *Runner) Adopt(ctx context.Context, version int64) error {
	g, err := r.load(ctx)
	if err != nil {
		return err
	}
	return r.db.Adopt(ctx, g, version, r.opts.LockTimeout)
}

func (r *Runner) Repair(ctx context.Context) error {
	g, err := r.load(ctx)
	if err != nil {
		return err
	}
	return r.db.Repair(ctx, g, r.opts.LockTimeout)
}

func shared(runners []*Runner) (store.DB, error) {
	if len(runners) == 0 {
		return store.DB{}, errors.New("select at least one group")
	}
	db := runners[0].db
	for _, r := range runners[1:] {
		if r.db != db {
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
		for _, g := range groups {
			state, err := db.State(ctx, tx, g.ID)
			if err != nil {
				return err
			}
			s := Status{State: state, Pending: []Version{}}
			if len(state.Applied) > 0 {
				s.Checkpoint = state.Applied[len(state.Applied)-1].Version
			}
			selected, err := db.Plan(ctx, tx, g, state, "up", 0)
			if err != nil {
				s.Mismatch = err.Error()
			}
			for _, c := range selected {
				s.Pending = append(s.Pending, Version{c.Version, c.Name})
			}
			out = append(out, s)
		}
		return nil
	})
	return out, err
}

// Inspect reads a snapshot of explicitly named tables for first-time adoption.
func (r *Runner) Inspect(ctx context.Context, tables []string) (Schema, error) {
	if len(tables) == 0 {
		return Schema{}, errors.New("specify at least one table")
	}
	var names []Name
	seen := map[Name]bool{}
	for _, table := range tables {
		n, err := r.db.Dialect.Name(strings.Split(table, ".")...)
		if err != nil {
			return Schema{}, err
		}
		if seen[n] {
			return Schema{}, fmt.Errorf("repeated table %s", n)
		}
		seen[n] = true
		names = append(names, n)
	}
	var result model.Schema
	err := r.db.Read(ctx, func(tx store.Queryer) error {
		var err error
		result, err = r.db.Inspect(ctx, tx, names, true)
		return err
	})
	if err != nil {
		return Schema{}, err
	}
	return Schema{path.Base(r.opts.Dir), r.db.Dialect, result.Tables()}, nil
}

func ParseVersion(value string) (int64, error) {
	if value == "" || strings.IndexFunc(value, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return 0, errors.New("version must be an unsigned decimal integer")
	}
	return strconv.ParseInt(value, 10, 64)
}
