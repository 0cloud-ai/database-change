package dbchange_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	dbchange "github.com/0cloud-ai/database-change"
)

func scenarioSQLiteRollback(t *testing.T) {
	ctx := scenarioContext(t)
	db := scenarioDB(t, dbchange.SQLite, filepath.Join(t.TempDir(), "shared.sqlite"))
	accounts := scenarioRunner(t, "sqlite-rollback", "accounts", db)
	billing := scenarioRunner(t, "sqlite-rollback", "billing", db)
	previous := scenarioRunner(t, "sqlite-rollback/previous-release", "billing", db)

	requireScenarioOK(t, dbchange.ValidateAll(ctx, accounts, billing, previous))
	plans, err := dbchange.Plans(ctx, dbchange.Upward, 0, accounts, billing)
	requireScenarioOK(t, err)
	if len(plans) != 2 || plans[0].Group != "accounts" || plans[1].Group != "billing" {
		t.Fatalf("unexpected batch plan: %+v", plans)
	}
	expectPlan(t, plans[0], 1)
	expectPlan(t, plans[1], 1, 2, 3)
	requireScenarioOK(t, accounts.Up(ctx, 0))
	requireScenarioOK(t, billing.Up(ctx, 0))
	expectCheckpoint(t, ctx, billing, 3)

	_, err = db.ExecContext(ctx, "UPDATE invoices SET status='changed' WHERE id=1")
	requireScenarioOK(t, err)
	expectScenarioError(t, previous.DownTo(ctx, 1), "expected one affected row, got 0")
	expectCheckpoint(t, ctx, billing, 3)
	var status string
	requireScenarioOK(t, db.QueryRowContext(ctx, "SELECT status FROM invoices WHERE id=1").Scan(&status))
	if status != "changed" {
		t.Fatalf("failed rollback changed application data: %s", status)
	}

	_, err = db.ExecContext(ctx, "UPDATE invoices SET status='ready' WHERE id=1")
	requireScenarioOK(t, err)
	requireScenarioOK(t, previous.DownTo(ctx, 1))
	expectCheckpoint(t, ctx, previous, 1)
	expectCheckpoint(t, ctx, accounts, 1)
	requireScenarioOK(t, previous.Down(ctx, 1))
	expectCheckpoint(t, ctx, previous, 0)
	expectCheckpoint(t, ctx, accounts, 1)
	var tables int
	requireScenarioOK(t, db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type='table' AND name='invoices'").Scan(&tables))
	if tables != 0 {
		t.Fatal("rolling the billing group back to zero left its invoices table")
	}
}

func scenarioOwnershipConflict(t *testing.T) {
	ctx := scenarioContext(t)
	db := scenarioDB(t, dbchange.SQLite, filepath.Join(t.TempDir(), "shared.sqlite"))
	accounts := scenarioRunner(t, "ownership-conflict", "accounts", db)
	billing := scenarioRunner(t, "ownership-conflict", "billing", db)

	requireScenarioOK(t, dbchange.ValidateAll(ctx, accounts, billing))
	_, err := dbchange.Plans(ctx, dbchange.Upward, 0, accounts, billing)
	expectScenarioError(t, err, "table main.invoices appears in both accounts and billing")
	expectCheckpoint(t, ctx, accounts, 0)
	expectCheckpoint(t, ctx, billing, 0)

	requireScenarioOK(t, accounts.Up(ctx, 0))
	expectScenarioError(t, billing.Up(ctx, 0), "table main.invoices belongs to migration group accounts")
	expectCheckpoint(t, ctx, accounts, 1)
	state := expectCheckpoint(t, ctx, billing, 0)
	if len(state.Applied) != 0 {
		t.Fatalf("conflicting group recorded migrations: %+v", state.Applied)
	}
}

func scenarioHistoryDrift(t *testing.T) {
	ctx := scenarioContext(t)
	db := scenarioDB(t, dbchange.SQLite, filepath.Join(t.TempDir(), "billing.sqlite"))
	published := scenarioRunner(t, "sqlite-rollback/previous-release", "billing", db)
	requireScenarioOK(t, published.Up(ctx, 0))

	edited := scenarioRunner(t, "history-drift", "billing", db)
	requireScenarioOK(t, edited.Validate(ctx))
	state := expectCheckpoint(t, ctx, edited, 1)
	if state.Mismatch == "" {
		t.Fatal("status failed to report the changed migration checksum")
	}
	_, err := edited.Plan(ctx, dbchange.Upward, 0)
	expectScenarioError(t, err, "migration history differs from source at applied version 1")
	expectScenarioError(t, edited.Up(ctx, 0), "migration history differs from source at applied version 1")
	expectScenarioError(t, edited.Down(ctx, 1), "migration history differs from source at applied version 1")
	state = expectCheckpoint(t, ctx, published, 1)
	if state.Mismatch != "" {
		t.Fatalf("rejected operations changed the original history: %s", state.Mismatch)
	}
}

func scenarioAdoption(t *testing.T) {
	ctx := scenarioContext(t)
	db := scenarioDB(t, dbchange.SQLite, filepath.Join(t.TempDir(), "billing.sqlite"))
	runner := scenarioRunner(t, "adoption", "billing", db)
	requireScenarioOK(t, runner.Validate(ctx))

	_, err := db.ExecContext(ctx, "CREATE TABLE invoices (id integer PRIMARY KEY)")
	requireScenarioOK(t, err)
	_, err = db.ExecContext(ctx, "INSERT INTO invoices VALUES (42)")
	requireScenarioOK(t, err)
	expectScenarioError(t, runner.Adopt(ctx, 1), "live database differs from baseline", "missing columns")
	expectCheckpoint(t, ctx, runner, 0)

	_, err = db.ExecContext(ctx, "ALTER TABLE invoices ADD COLUMN status text NOT NULL DEFAULT 'pending'")
	requireScenarioOK(t, err)
	snapshot, err := runner.Inspect(ctx, []string{"invoices"})
	requireScenarioOK(t, err)
	if len(snapshot.Tables) != 1 || len(snapshot.Tables[0].Columns) != 2 {
		t.Fatalf("unexpected live schema: %+v", snapshot)
	}
	requireScenarioOK(t, runner.Adopt(ctx, 1))
	requireScenarioOK(t, runner.Adopt(ctx, 1))
	state := expectCheckpoint(t, ctx, runner, 1)
	if state.Baseline != 1 {
		t.Fatalf("adoption baseline = %d, want 1", state.Baseline)
	}
	expectScenarioError(t, runner.Down(ctx, 1), "rollback would cross adoption baseline 1")
	var id int
	requireScenarioOK(t, db.QueryRowContext(ctx, "SELECT id FROM invoices").Scan(&id))
	if id != 42 {
		t.Fatalf("adoption changed the existing invoice ID to %d", id)
	}
}

func serverScenarioDB(t *testing.T, dialect dbchange.Dialect) *sql.DB {
	t.Helper()
	key := "DBCHANGE_POSTGRES_TEST_URL"
	if dialect == dbchange.MySQL {
		key = "DBCHANGE_MYSQL_TEST_URL"
	}
	dsn := os.Getenv(key)
	if dsn == "" {
		t.Skipf("%s is required for this server scenario", key)
	}
	return scenarioDB(t, dialect, dsn)
}

func scenarioServers(t *testing.T) {
	for _, dialect := range []dbchange.Dialect{dbchange.Postgres, dbchange.MySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			ctx := scenarioContext(t)
			db := serverScenarioDB(t, dialect)
			runner := scenarioRunner(t, "servers", string(dialect), db)
			requireScenarioOK(t, runner.Validate(ctx))
			requireScenarioOK(t, runner.Up(ctx, 1))
			expectCheckpoint(t, ctx, runner, 1)
			requireScenarioOK(t, runner.Up(ctx, 0))
			expectCheckpoint(t, ctx, runner, 2)
			plan, err := runner.Plan(ctx, dbchange.Downward, 2)
			requireScenarioOK(t, err)
			expectPlan(t, plan, 2, 1)
			requireScenarioOK(t, runner.Down(ctx, 2))
			expectCheckpoint(t, ctx, runner, 0)
		})
	}
}

func scenarioFailedUpgrade(t *testing.T) {
	for _, dialect := range []dbchange.Dialect{dbchange.SQLite, dbchange.Postgres, dbchange.MySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			ctx := scenarioContext(t)
			var db *sql.DB
			if dialect == dbchange.SQLite {
				db = scenarioDB(t, dialect, filepath.Join(t.TempDir(), "failed.sqlite"))
			} else {
				db = serverScenarioDB(t, dialect)
			}
			table := "dbchange_scenario_failed_upgrade"
			if dialect == dbchange.Postgres {
				table = "public." + table
			}
			runner := scenarioRunner(t, "failed-upgrade", "failed_"+string(dialect), db)
			requireScenarioOK(t, runner.Validate(ctx))
			requireScenarioOK(t, runner.Up(ctx, 1))
			_, err := db.ExecContext(ctx, "INSERT INTO "+table+" (id,code) VALUES (1,7),(2,7)")
			requireScenarioOK(t, err)
			expectScenarioError(t, runner.Up(ctx, 0), "up 2", "0002_unique.up.sql")
			state := expectCheckpoint(t, ctx, runner, 1)
			if (state.Journal != nil) != (dialect == dbchange.MySQL) {
				t.Fatalf("unexpected interrupted-DDL journal for %s: %+v", dialect, state.Journal)
			}
			var rows int
			requireScenarioOK(t, db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&rows))
			if rows != 2 {
				t.Fatalf("failed upgrade affected existing rows: %d", rows)
			}
			if dialect == dbchange.MySQL {
				expectScenarioError(t, runner.Up(ctx, 0), "unresolved DDL")
				requireScenarioOK(t, runner.Repair(ctx))
				state = expectCheckpoint(t, ctx, runner, 1)
				if state.Journal != nil {
					t.Fatalf("repair left the interrupted journal: %+v", state.Journal)
				}
			}
			_, err = db.ExecContext(ctx, "DELETE FROM "+table+" WHERE id=2")
			requireScenarioOK(t, err)
			requireScenarioOK(t, runner.Up(ctx, 0))
			expectCheckpoint(t, ctx, runner, 2)
			requireScenarioOK(t, runner.Down(ctx, 2))
			expectCheckpoint(t, ctx, runner, 0)
		})
	}
}
