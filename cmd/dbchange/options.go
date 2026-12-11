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
	command   string
	operation dbchange.Command
	json      bool
	name      string
	version   int64
	tables    []string
	table     string
	dialect   model.Dialect
}

type tableFlags []string

func (t *tableFlags) String() string     { return strings.Join(*t, ", ") }
func (t *tableFlags) Set(s string) error { *t = append(*t, s); return nil }

const usageText = `Usage: dbchange [--dir <group-or-root>] <command> [options]
  exec|plan migrate [--to VERSION]
  exec|plan up [--steps N]
  exec|plan down (--steps N | --to VERSION)
  exec|plan repair
  exec|plan adopt --version VERSION
  status [--table NAME]
  init --table NAME [--table NAME ...] [--dialect DIALECT]
  create [--version VERSION] NAME
  validate
  schema
  version
  help

Every command accepts --json. Online commands read DATABASE_URL.
`

func usage(w io.Writer) {
	fmt.Fprint(w, usageText)
}

func parse(args []string) (string, options, error) {
	global := flag.NewFlagSet("dbchange", flag.ContinueOnError)
	global.SetOutput(io.Discard)
	dir := global.String("dir", "", "")
	var o options
	global.BoolVar(&o.json, "json", false, "")
	if err := global.Parse(args); err != nil {
		return "", o, err
	}
	args = global.Args()
	if len(args) == 0 {
		return "", o, usageError("command required")
	}
	o.command = args[0]
	args = args[1:]
	f := flag.NewFlagSet(o.command, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.BoolVar(&o.json, "json", o.json, "")
	f.StringVar(dir, "dir", *dir, "")
	var version, target, dialect string
	var tables tableFlags
	switch o.command {
	case "exec", "plan":
		if len(args) == 0 {
			return "", o, usageError(o.command + " requires an operation")
		}
		o.operation.Action = args[0]
		args = args[1:]
		switch o.operation.Action {
		case "up":
			f.IntVar(&o.operation.Steps, "steps", 0, "")
		case "down":
			f.IntVar(&o.operation.Steps, "steps", 0, "")
			f.StringVar(&target, "to", "", "")
		case "migrate":
			f.StringVar(&target, "to", "", "")
		case "adopt":
			f.StringVar(&version, "version", "", "")
		case "repair":
		default:
			return "", o, usageError("unknown operation " + o.operation.Action)
		}
	case "create":
		f.StringVar(&version, "version", "", "")
	case "init":
		f.Var(&tables, "table", "")
		f.StringVar(&dialect, "dialect", "", "")
	case "status":
		f.StringVar(&o.table, "table", "", "")
	case "validate", "schema", "help", "version":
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
	if o.command != "help" && o.command != "version" && *dir == "" {
		return "", o, usageError("--dir is required")
	}
	var fieldError error
	f.Visit(func(option *flag.Flag) {
		switch option.Name {
		case "steps":
			if o.operation.Steps <= 0 {
				fieldError = usageError("--steps must be positive")
			}
		case "to":
			v, err := dbchange.ParseVersion(target)
			if err != nil {
				fieldError = usageError("--to must be a non-negative integer")
			} else {
				o.operation.Target = &v
			}
		case "version":
			v, err := dbchange.ParseVersion(version)
			if err != nil || v == 0 {
				fieldError = usageError("--version must be a positive integer")
			} else {
				o.version, o.operation.Version = v, v
			}
		case "table":
			if o.command == "status" && o.table == "" {
				fieldError = usageError("--table must name a table")
			}
		}
	})
	if fieldError != nil {
		return "", o, fieldError
	}
	if o.operation.Action != "" {
		if err := o.operation.Validate(1); err != nil {
			return "", o, usageError(err.Error())
		}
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
