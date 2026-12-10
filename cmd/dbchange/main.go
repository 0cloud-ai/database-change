package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/internal/source"
)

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
		fmt.Fprintln(out, buildVersion())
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
		if o.from != nil {
			return usageError("--from requires a single group directory")
		}
		if o.command == "migrate" && o.targetFlag {
			return usageError("--to requires a single group directory")
		}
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
	online := o.command != "validate" && o.command != "schema" && o.from == nil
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

	var pool *sql.DB
	if online {
		pool, err = dbchange.Open(dialect, os.Getenv("DATABASE_URL"))
		if err != nil {
			return err
		}
		defer pool.Close()
	}
	runners := make([]*dbchange.Runner, 0, len(dirs))
	for _, d := range dirs {
		r, err := dbchange.New(fsys, pool, dbchange.Options{Dir: d})
		if err != nil {
			return err
		}
		runners = append(runners, r)
	}
	var target *int64
	if o.targetFlag {
		target = &o.target
	}
	if o.emitJSON {
		opts := dbchange.ExportOptions{Direction: o.direction, Steps: o.steps, FromVersion: o.from, ToVersion: target}
		plans, err := dbchange.ExportPlans(ctx, opts, runners...)
		if err != nil {
			return err
		}
		if batch {
			return writeJSON(out, plans)
		}
		return writeJSON(out, plans[0])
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
	case "migrate":
		if err := dbchange.MigrateAll(ctx, target, runners...); err != nil {
			return err
		}
		for _, d := range dirs {
			fmt.Fprintf(out, "%s: at target version\n", filepath.Base(d))
		}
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

var version string

func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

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
