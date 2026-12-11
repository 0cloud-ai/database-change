package scenario_test

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

func TestFailedUpgradePreservesDataAndCheckpoint(t *testing.T) {
	for _, dialect := range []dbchange.Dialect{dbchange.SQLite, dbchange.Postgres, dbchange.MySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			ctx := scenariotest.Context(t)
			var db *sql.DB
			if dialect == dbchange.SQLite {
				db = scenariotest.DB(t, dialect, filepath.Join(t.TempDir(), "failed.sqlite"))
			} else {
				db = scenariotest.ServerDB(t, dialect)
			}
			table := "dbchange_scenario_failed_upgrade"
			if dialect == dbchange.Postgres {
				table = "public." + table
			}
			runner := scenariotest.Runner(t, ".", "failed_"+string(dialect), db)
			scenariotest.OK(t, runner.Validate(ctx))
			scenariotest.OK(t, runner.Up(ctx, 1))
			_, err := db.ExecContext(ctx, "INSERT INTO "+table+" (id,code) VALUES (1,7),(2,7)")
			scenariotest.OK(t, err)
			scenariotest.ErrorContains(t, runner.Up(ctx, 0), "up 2", "0002_unique.up.sql")
			state := scenariotest.Checkpoint(t, ctx, runner, 1)
			if (state.Journal != nil) != (dialect == dbchange.MySQL) {
				t.Fatalf("unexpected interrupted-DDL journal for %s: %+v", dialect, state.Journal)
			}
			var rows int
			scenariotest.OK(t, db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&rows))
			if rows != 2 {
				t.Fatalf("failed upgrade affected existing rows: %d", rows)
			}
			if dialect == dbchange.MySQL {
				scenariotest.ErrorContains(t, runner.Up(ctx, 0), "unresolved DDL")
				plan, err := dbchange.PlanCommand(ctx, dbchange.Command{Action: "repair"}, runner)
				scenariotest.OK(t, err)
				ops := plan.Groups[0].Batches[0].Operations
				if len(ops) != 1 || !strings.Contains(ops[0].SQL, "DELETE FROM _dbchange_journal") {
					t.Fatalf("unexpected repair plan: %+v", ops)
				}
				if state = scenariotest.Checkpoint(t, ctx, runner, 1); state.Journal == nil {
					t.Fatal("planning a repair cleared the journal")
				}
				scenariotest.OK(t, runner.Repair(ctx))
				state = scenariotest.Checkpoint(t, ctx, runner, 1)
				if state.Journal != nil {
					t.Fatalf("repair left the interrupted journal: %+v", state.Journal)
				}
			}
			_, err = db.ExecContext(ctx, "DELETE FROM "+table+" WHERE id=2")
			scenariotest.OK(t, err)
			scenariotest.OK(t, runner.Up(ctx, 0))
			scenariotest.Checkpoint(t, ctx, runner, 2)
			scenariotest.OK(t, runner.Down(ctx, 2))
			scenariotest.Checkpoint(t, ctx, runner, 0)
		})
	}
}
