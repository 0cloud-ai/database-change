package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/internal/model"
	"github.com/0cloud-ai/database-change/internal/source"
)

type usageError string

func (e usageError) Error() string { return string(e) }

type options struct {
	command    string
	direction  dbchange.Direction
	steps      int
	stepFlag   bool
	version    int64
	target     int64
	targetFlag bool
	json       bool
	name       string
	tables     []string
	dialect    model.Dialect
}

type tableFlags []string

func (t *tableFlags) String() string     { return strings.Join(*t, ", ") }
func (t *tableFlags) Set(s string) error { *t = append(*t, s); return nil }

func usage(w io.Writer) {
	fmt.Fprintln(w, "Usage: dbchange --dir <group-or-root> <command> [options]")
	fmt.Fprintln(w, "Commands: create, validate, schema, init, adopt, status, plan, up, down, repair, version")
	fmt.Fprintln(w, "Use plan up|down; up --steps N; down --steps N or --to VERSION.")
	fmt.Fprintln(w, "Online commands read DATABASE_URL. init takes repeatable --table and an optional --dialect.")
}

func parse(args []string) (string, options, error) {
	global := flag.NewFlagSet("dbchange", flag.ContinueOnError)
	global.SetOutput(io.Discard)
	dir := global.String("dir", "", "")
	if err := global.Parse(args); err != nil {
		return "", options{}, err
	}
	args = global.Args()
	if len(args) == 0 {
		return "", options{}, usageError("command required")
	}
	o := options{command: args[0]}
	if o.command == "help" || o.command == "version" {
		return *dir, o, nil
	}
	if *dir == "" {
		return "", o, usageError("--dir is required")
	}
	args = args[1:]
	f := flag.NewFlagSet(o.command, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	var version, target, dialect string
	var tables tableFlags
	switch o.command {
	case "plan":
		if len(args) == 0 || (args[0] != "up" && args[0] != "down") {
			return "", o, usageError("plan requires up or down")
		}
		o.direction = dbchange.Direction(args[0])
		args = args[1:]
		f.BoolVar(&o.json, "json", false, "")
		f.IntVar(&o.steps, "steps", 0, "")
	case "up":
		f.IntVar(&o.steps, "steps", 0, "")
	case "down":
		f.IntVar(&o.steps, "steps", 0, "")
		f.StringVar(&target, "to", "", "")
	case "status", "schema":
		f.BoolVar(&o.json, "json", false, "")
	case "create", "adopt":
		f.StringVar(&version, "version", "", "")
	case "init":
		f.Var(&tables, "table", "")
		f.StringVar(&dialect, "dialect", "", "")
	case "validate", "repair":
	default:
		return "", o, usageError("unknown command " + o.command)
	}
	if err := f.Parse(args); err != nil {
		return "", o, err
	}
	if o.command == "create" && f.NArg() == 1 {
		o.name = f.Arg(0)
	} else if f.NArg() != 0 || o.command == "create" {
		return "", o, usageError("invalid arguments for " + o.command)
	}
	f.Visit(func(flag *flag.Flag) {
		if flag.Name == "steps" {
			o.stepFlag = true
		}
		if flag.Name == "to" {
			o.targetFlag = true
		}
	})
	if o.stepFlag && o.steps <= 0 {
		return "", o, usageError("--steps must be positive")
	}
	if o.command == "down" && o.stepFlag == o.targetFlag {
		return "", o, usageError("down requires exactly one of --steps or --to")
	}
	if o.command == "plan" && o.direction == dbchange.Downward && !o.stepFlag {
		return "", o, usageError("plan down requires --steps")
	}
	if version != "" || o.command == "adopt" {
		v, err := dbchange.ParseVersion(version)
		if err != nil || v <= 0 {
			return "", o, usageError("--version must be a positive integer")
		}
		o.version = v
	}
	if o.targetFlag {
		v, err := dbchange.ParseVersion(target)
		if err != nil {
			return "", o, usageError("--to must be a non-negative integer")
		}
		o.target = v
	}
	o.tables, o.dialect = tables, model.Dialect(dialect)
	if o.dialect != "" && !o.dialect.Valid() {
		return "", o, usageError("unsupported SQL dialect")
	}
	if o.command == "init" && len(o.tables) == 0 {
		return "", o, usageError("init requires --table")
	}
	return *dir, o, nil
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func run(ctx context.Context, args []string, out io.Writer) error {
	dir, o, err := parse(args)
	if errors.Is(err, flag.ErrHelp) {
		usage(out)
		return nil
	}
	if err != nil {
		return usageError(err.Error())
	}
	if o.command == "help" {
		usage(out)
		return nil
	}
	if o.command == "version" {
		fmt.Fprintln(out, version)
		return nil
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	fsys := os.DirFS(filepath.Dir(absolute))
	base := filepath.Base(absolute)
	dirs, batch, discoverErr := source.Discover(fsys, base)
	if discoverErr != nil && (o.command == "init" || o.command == "create") {
		entries, readErr := fs.ReadDir(fsys, base)
		if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
			return readErr
		}
		empty := true
		for _, entry := range entries {
			switch entry.Name() {
			case "group.json", "collection.json", ".dbchange.lock":
			default:
				empty = false
			}
		}
		if empty {
			dirs, discoverErr = []string{base}, nil
		}
	}
	if discoverErr != nil {
		return usageError(discoverErr.Error())
	}
	if batch {
		switch o.command {
		case "create", "init", "adopt", "down", "repair":
			return usageError(o.command + " requires a single group directory")
		}
	}
	if o.command == "create" {
		v, err := create(ctx, absolute, o.name, o.version)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: created migration %d\n", base, v)
		return nil
	}
	dialect, err := source.Dialect(fsys, dirs[0])
	if err != nil {
		return err
	}
	if o.command == "init" && o.dialect != "" {
		dialect = o.dialect
	}
	online := o.command != "validate" && o.command != "schema"
	if online {
		for _, d := range dirs {
			current, err := source.Dialect(fsys, d)
			if err != nil {
				return err
			}
			if o.command != "init" && current != dialect {
				return errors.New("online batches require one SQL dialect and one database")
			}
		}
	}
	if o.command == "init" {
		db, err := dbchange.Open(dialect, os.Getenv("DATABASE_URL"))
		if err != nil {
			return err
		}
		defer db.Close()
		if err := initGroup(ctx, db, dialect, absolute, o.tables); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: generated baseline 0001 and table DDL\n", base)
		return nil
	}
	runners := make([]*dbchange.Runner, 0, len(dirs))
	if online {
		db, err := dbchange.Open(dialect, os.Getenv("DATABASE_URL"))
		if err != nil {
			return err
		}
		defer db.Close()
		for _, d := range dirs {
			r, err := dbchange.New(fsys, db, dbchange.Options{Dir: d})
			if err != nil {
				return err
			}
			runners = append(runners, r)
		}
	} else {
		for _, d := range dirs {
			r, err := dbchange.New(fsys, nil, dbchange.Options{Dir: d})
			if err != nil {
				return err
			}
			runners = append(runners, r)
		}
	}
	first := runners[0]
	switch o.command {
	case "validate":
		if err := dbchange.ValidateAll(ctx, runners...); err != nil {
			return err
		}
		for _, d := range dirs {
			fmt.Fprintf(out, "%s: valid\n", filepath.Base(d))
		}
	case "schema":
		all := make([]dbchange.Schema, 0, len(runners))
		for _, r := range runners {
			s, err := r.Schema(ctx)
			if err != nil {
				return err
			}
			all = append(all, s)
		}
		if o.json {
			if batch {
				return writeJSON(out, all)
			}
			return writeJSON(out, all[0])
		}
		for _, schema := range all {
			fmt.Fprintf(out, "%s (%s)\n", schema.Group, schema.Dialect)
			for _, table := range schema.Tables {
				create, indexes, foreign := schema.Dialect.TableSQL(table)
				fmt.Fprintln(out, create)
				for _, statement := range append(indexes, foreign...) {
					fmt.Fprintln(out, statement)
				}
			}
		}
	case "status":
		states, err := dbchange.Statuses(ctx, runners...)
		if err != nil {
			return err
		}
		if o.json {
			if batch {
				return writeJSON(out, states)
			}
			return writeJSON(out, states[0])
		}
		for _, s := range states {
			fmt.Fprintf(out, "%s: checkpoint %d (%d pending)\n", s.Group, s.Checkpoint, len(s.Pending))
			if s.Mismatch != "" {
				fmt.Fprintf(out, "  %s\n", s.Mismatch)
			}
		}
	case "plan":
		plans, err := dbchange.Plans(ctx, o.direction, o.steps, runners...)
		if o.json {
			if batch {
				return errors.Join(err, writeJSON(out, plans))
			}
			if len(plans) == 1 {
				return errors.Join(err, writeJSON(out, plans[0]))
			}
		}
		for _, p := range plans {
			fmt.Fprintf(out, "%s %s:\n", p.Group, p.Direction)
			for _, v := range p.Versions {
				fmt.Fprintf(out, "  %d %s\n", v.Version, v.Name)
			}
		}
		return err
	case "up":
		if batch {
			if _, err := dbchange.Plans(ctx, dbchange.Upward, o.steps, runners...); err != nil {
				return err
			}
		}
		for i, r := range runners {
			if err := r.Up(ctx, o.steps); err != nil {
				if i+1 < len(dirs) {
					fmt.Fprintln(out, "Unstarted:", strings.Join(dirs[i+1:], ", "))
				}
				return err
			}
			fmt.Fprintf(out, "%s: upgrade complete\n", filepath.Base(dirs[i]))
		}
	case "down":
		if o.targetFlag {
			return first.DownTo(ctx, o.target)
		}
		return first.Down(ctx, o.steps)
	case "adopt":
		return first.Adopt(ctx, o.version)
	case "repair":
		return first.Repair(ctx)
	}
	return nil
}

var version = "dev"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "dbchange:", err)
		var usageErr usageError
		if errors.As(err, &usageErr) {
			usage(os.Stderr)
			os.Exit(2)
		}
		os.Exit(1)
	}
}
