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
	"syscall"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/internal/source"
	"github.com/0cloud-ai/database-change/internal/store"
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
		if o.json {
			return writeJSON(out, map[string]string{"usage": usageText})
		}
		usage(out)
		return nil
	}
	if o.command == "version" {
		if o.json {
			return writeJSON(out, map[string]string{"version": buildVersion()})
		}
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
		switch o.command {
		case "create", "init":
			return usageError(o.command + " requires a single group directory")
		case "exec", "plan":
			if err := o.operation.Validate(2); err != nil {
				return usageError(err.Error())
			}
		}
	}
	if o.command == "create" {
		v, err := create(ctx, absolute, o.name, o.version)
		if err != nil {
			return err
		}
		if o.json {
			return writeJSON(out, map[string]any{"group": base, "version": v, "name": o.name})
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
		db, err := dbchange.OpenReadOnly(dialect, os.Getenv("DATABASE_URL"))
		if err != nil {
			return err
		}
		defer db.Close()
		if err := initGroup(ctx, db, dialect, absolute, o.tables); err != nil {
			return err
		}
		if o.json {
			return writeJSON(out, map[string]any{"group": base, "dialect": dialect, "version": 1, "tables": o.tables})
		}
		fmt.Fprintf(out, "%s: generated baseline 0001 and table DDL\n", base)
		return nil
	}

	var pool *sql.DB
	if online {
		open := dbchange.OpenReadOnly
		if o.command == "exec" {
			open = dbchange.Open
		}
		pool, err = open(dialect, os.Getenv("DATABASE_URL"))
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
	switch o.command {
	case "validate":
		if err := dbchange.ValidateAll(ctx, runners...); err != nil {
			return err
		}
		if o.json {
			return writeJSON(out, map[string]any{"valid": true, "groups": dirs})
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
		if o.table != "" {
			state, err := dbchange.TableStatus(ctx, o.table, runners...)
			if err != nil {
				return err
			}
			if o.json {
				return writeJSON(out, state)
			}
			fmt.Fprintf(out, "%s belongs to %s, checkpoint %d (%d pending)\n", state.Table, state.Group, state.Checkpoint, len(state.Pending))
			if state.Mismatch != "" {
				fmt.Fprintln(out, state.Mismatch)
			}
			return nil
		}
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
		p, err := dbchange.PlanCommand(ctx, o.operation, runners...)
		if err != nil {
			return err
		}
		if o.json {
			return writeJSON(out, p)
		}
		if len(p.Bootstrap) != 0 {
			fmt.Fprintln(out, "Initialize migration metadata")
			printBatches(out, p.Bootstrap)
		}
		for _, g := range p.Groups {
			fmt.Fprintf(out, "%s %s %d -> %d\n", g.Group, g.Direction, g.FromVersion, g.ToVersion)
			printBatches(out, g.Batches)
		}
	case "exec":
		results, err := dbchange.ExecuteCommand(ctx, o.operation, runners...)
		if o.json {
			result := map[string]any{"action": o.operation.Action, "ok": err == nil, "groups": results}
			return errors.Join(err, writeJSON(out, result))
		}
		for _, g := range results {
			fmt.Fprintf(out, "%s %s %d -> %d\n", g.Group, g.Direction, g.FromVersion, g.ToVersion)
		}
		return err
	}
	return nil
}

func printBatches(w io.Writer, batches []store.Batch) {
	for _, batch := range batches {
		if batch.Transactional {
			fmt.Fprintln(w, "  Transaction")
		} else {
			fmt.Fprintln(w, "  Outside a transaction")
		}
		for _, op := range batch.Operations {
			fmt.Fprintf(w, "    %s %s\n", op.Kind, op.SQL)
			if len(op.Args) != 0 {
				fmt.Fprintf(w, "      arguments %v\n", op.Args)
			}
		}
	}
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
