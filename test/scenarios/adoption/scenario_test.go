package scenario_test

import (
	"path/filepath"
	"testing"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

func TestAdoptVerifiesBaselineAndPreservesData(t *testing.T) {
	ctx := scenariotest.Context(t)
	db := scenariotest.DB(t, dbchange.SQLite, filepath.Join(t.TempDir(), "billing.sqlite"))
	runner := scenariotest.Runner(t, ".", "billing", db)
	scenariotest.OK(t, runner.Validate(ctx))

	_, err := db.ExecContext(ctx, "CREATE TABLE invoices (id integer PRIMARY KEY)")
	scenariotest.OK(t, err)
	_, err = db.ExecContext(ctx, "INSERT INTO invoices VALUES (42)")
	scenariotest.OK(t, err)
	scenariotest.ErrorContains(t, runner.Adopt(ctx, 1), "live database differs from baseline", "missing columns")
	scenariotest.Checkpoint(t, ctx, runner, 0)

	_, err = db.ExecContext(ctx, "ALTER TABLE invoices ADD COLUMN status text NOT NULL DEFAULT 'pending'")
	scenariotest.OK(t, err)
	snapshot, err := runner.Inspect(ctx, []string{"invoices"})
	scenariotest.OK(t, err)
	if len(snapshot.Tables) != 1 || len(snapshot.Tables[0].Columns) != 2 {
		t.Fatalf("unexpected live schema: %+v", snapshot)
	}
	scenariotest.OK(t, runner.Adopt(ctx, 1))
	scenariotest.OK(t, runner.Adopt(ctx, 1))
	state := scenariotest.Checkpoint(t, ctx, runner, 1)
	if state.Baseline != 1 {
		t.Fatalf("adoption baseline = %d, want 1", state.Baseline)
	}
	scenariotest.ErrorContains(t, runner.Down(ctx, 1), "rollback would cross adoption baseline 1")
	var id int
	scenariotest.OK(t, db.QueryRowContext(ctx, "SELECT id FROM invoices").Scan(&id))
	if id != 42 {
		t.Fatalf("adoption changed the existing invoice ID to %d", id)
	}
}
