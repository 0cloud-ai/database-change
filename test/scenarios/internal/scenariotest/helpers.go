// Package scenariotest provides setup and assertion helpers for Go API scenarios.
package scenariotest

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

func Context(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func Runner(t *testing.T, root, group string, db *sql.DB) *dbchange.Runner {
	t.Helper()
	files := os.DirFS(root)
	runner, err := dbchange.New(files, db, dbchange.Options{Dir: "migrations/" + group})
	if err != nil {
		t.Fatal(err)
	}
	return runner
}

func DB(t *testing.T, dialect dbchange.Dialect, dsn string) *sql.DB {
	t.Helper()
	db, err := dbchange.Open(dialect, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func ServerDB(t *testing.T, dialect dbchange.Dialect) *sql.DB {
	t.Helper()
	key := "DBCHANGE_POSTGRES_TEST_URL"
	if dialect == dbchange.MySQL {
		key = "DBCHANGE_MYSQL_TEST_URL"
	}
	dsn := os.Getenv(key)
	if dsn == "" {
		t.Skipf("%s is required for this server scenario", key)
	}
	return DB(t, dialect, dsn)
}

func ErrorContains(t *testing.T, err error, fragments ...string) {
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

func OK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func Checkpoint(t *testing.T, ctx context.Context, runner *dbchange.Runner, want int64) dbchange.Status {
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

func PlanVersions(t *testing.T, plan dbchange.Plan, want ...int64) {
	t.Helper()
	versions := make([]int64, 0, len(plan.Versions))
	for _, version := range plan.Versions {
		versions = append(versions, version.Version)
	}
	if !slices.Equal(versions, want) {
		t.Fatalf("group %s planned versions = %v, want %v", plan.Group, versions, want)
	}
}
func SQLite(t *testing.T) (*sql.DB, string) {
	t.Helper()
	filename := filepath.Join(t.TempDir(), "billing.sqlite")
	return DB(t, dbchange.SQLite, filename), filename
}

func DatabaseNotCreated(t *testing.T, filename string) {
	t.Helper()
	if _, err := os.Stat(filename); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("rejected migration accessed the SQLite database: %v", err)
	}
}
