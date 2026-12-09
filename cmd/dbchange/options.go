package main

import (
	"flag"
	"fmt"
	"io"
	"strings"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/internal/model"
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
