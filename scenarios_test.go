package dbchange_test

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	dbchange "github.com/0cloud-ai/database-change"
)

func TestScenarios(t *testing.T) {
	t.Run("offline", scenarioOffline)
	t.Run("ddl-only", scenarioDDLOnly)
	t.Run("sqlite-rollback", scenarioSQLiteRollback)
	t.Run("ownership-conflict", scenarioOwnershipConflict)
	t.Run("history-drift", scenarioHistoryDrift)
	t.Run("adoption", scenarioAdoption)
	t.Run("servers", scenarioServers)
	t.Run("failed-upgrade", scenarioFailedUpgrade)

	for _, test := range []struct {
		name string
		want []string
	}{
		{"ddl-mismatch", []string{"changes and ddl disagree", "main.invoices column status"}},
		{"missing-ddl", []string{"changes and ddl disagree", "unexpected table main.invoices"}},
		{"missing-down", []string{"migration 1 requires an up and down file"}},
		{"duplicate-version", []string{"duplicate or mismatched migration 1"}},
		{"invalid-up", []string{"0001_create.up.sql: line 1", "unfinished quoted token"}},
		{"invalid-down", []string{"0002_status.down.sql: line 1", "cannot drop column missing"}},
		{"non-inverse-ddl", []string{"0002_status.down.sql does not restore the preceding schema"}},
		{"non-inverse-dml", []string{"migration 2 has non-inverse DML on main.invoices"}},
		{"unsupported-dml", []string{"0002_seed.up.sql: line 1", "unsupported or statically irreversible operation"}},
		{"ddl-only-dml", []string{"0002_seed.up.sql:1: disableDml allows only DDL"}},
		{"ddl-only-down", []string{"0001_create.down.sql:1: disableDml allows only DDL"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := scenarioContext(t)
			offline := scenarioRunner(t, test.name, "billing", nil)
			expectScenarioError(t, offline.Validate(ctx), test.want...)

			// Even an online caller must fail validation before opening the database.
			filename := filepath.Join(t.TempDir(), "billing.sqlite")
			db := scenarioDB(t, dbchange.SQLite, filename)
			online := scenarioRunner(t, test.name, "billing", db)
			expectScenarioError(t, online.Up(ctx, 0), test.want...)
			if _, err := os.Stat(filename); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("rejected migration accessed the SQLite database: %v", err)
			}
		})
	}
}

func scenarioContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func scenarioRunner(t *testing.T, scenario, group string, db *sql.DB) *dbchange.Runner {
	t.Helper()
	files := os.DirFS(filepath.Join("testdata", "scenarios", scenario))
	runner, err := dbchange.New(files, db, dbchange.Options{Dir: "migrations/" + group})
	if err != nil {
		t.Fatal(err)
	}
	return runner
}

func scenarioDB(t *testing.T, dialect dbchange.Dialect, dsn string) *sql.DB {
	t.Helper()
	db, err := dbchange.Open(dialect, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func expectScenarioError(t *testing.T, err error, fragments ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected an error containing %q", fragments)
	}
	for _, fragment := range fragments {
		if !strings.Contains(err.Error(), fragment) {
			t.Fatalf("expected %q in error, got %v", fragment, err)
		}
	}
}

func requireScenarioOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func expectCheckpoint(t *testing.T, ctx context.Context, runner *dbchange.Runner, want int64) dbchange.Status {
	t.Helper()
	state, err := runner.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Checkpoint != want {
		t.Fatalf("group %s checkpoint = %d, want %d", state.Group, state.Checkpoint, want)
	}
	return state
}

func expectPlan(t *testing.T, plan dbchange.Plan, want ...int64) {
	t.Helper()
	versions := make([]int64, 0, len(plan.Versions))
	for _, version := range plan.Versions {
		versions = append(versions, version.Version)
	}
	if !slices.Equal(versions, want) {
		t.Fatalf("group %s planned versions = %v, want %v", plan.Group, versions, want)
	}
}

func scenarioOffline(t *testing.T) {
	ctx := scenarioContext(t)
	var runners []*dbchange.Runner
	for _, dialect := range []dbchange.Dialect{dbchange.Postgres, dbchange.MySQL, dbchange.SQLite} {
		group := string(dialect)
		runner := scenarioRunner(t, "offline", group, nil)
		runners = append(runners, runner)
		schema, err := runner.Schema(ctx)
		requireScenarioOK(t, err)
		if schema.Dialect != dialect || schema.Group != group || len(schema.Tables) != 1 ||
			schema.Tables[0].Name.Table != "events" {
			t.Fatalf("unexpected offline schema for %s: %+v", group, schema)
		}
		expectScenarioError(t, runner.Up(ctx, 0), "this command requires a database connection")
	}
	requireScenarioOK(t, dbchange.ValidateAll(ctx, runners...))
}

func scenarioDDLOnly(t *testing.T) {
	ctx := scenarioContext(t)
	db := scenarioDB(t, dbchange.SQLite, filepath.Join(t.TempDir(), "billing.sqlite"))
	runner := scenarioRunner(t, "ddl-only", "billing", db)
	requireScenarioOK(t, runner.Validate(ctx))
	requireScenarioOK(t, runner.Up(ctx, 0))
	expectCheckpoint(t, ctx, runner, 1)
	requireScenarioOK(t, runner.Down(ctx, 1))
	expectCheckpoint(t, ctx, runner, 0)
}
