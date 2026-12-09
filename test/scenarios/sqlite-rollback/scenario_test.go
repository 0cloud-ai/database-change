package scenario_test

import (
	"path/filepath"
	"testing"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

func TestRollbackFromPreviousRelease(t *testing.T) {
	ctx := scenariotest.Context(t)
	db := scenariotest.DB(t, dbchange.SQLite, filepath.Join(t.TempDir(), "shared.sqlite"))
	accounts := scenariotest.Runner(t, ".", "accounts", db)
	billing := scenariotest.Runner(t, ".", "billing", db)
	previous := scenariotest.Runner(t, "previous-release", "billing", db)

	scenariotest.OK(t, dbchange.ValidateAll(ctx, accounts, billing, previous))
	plans, err := dbchange.Plans(ctx, dbchange.Upward, 0, accounts, billing)
	scenariotest.OK(t, err)
	if len(plans) != 2 || plans[0].Group != "accounts" || plans[1].Group != "billing" {
		t.Fatalf("unexpected batch plan: %+v", plans)
	}
	scenariotest.PlanVersions(t, plans[0], 1)
	scenariotest.PlanVersions(t, plans[1], 1, 2, 3)
	scenariotest.OK(t, accounts.Up(ctx, 0))
	scenariotest.OK(t, billing.Up(ctx, 0))
	scenariotest.Checkpoint(t, ctx, billing, 3)

	_, err = db.ExecContext(ctx, "UPDATE invoices SET status='changed' WHERE id=1")
	scenariotest.OK(t, err)
	scenariotest.ErrorContains(t, previous.DownTo(ctx, 1), "expected one affected row, got 0")
	scenariotest.Checkpoint(t, ctx, billing, 3)
	var status string
	scenariotest.OK(t, db.QueryRowContext(ctx, "SELECT status FROM invoices WHERE id=1").Scan(&status))
	if status != "changed" {
		t.Fatalf("failed rollback changed application data: %s", status)
	}

	_, err = db.ExecContext(ctx, "UPDATE invoices SET status='ready' WHERE id=1")
	scenariotest.OK(t, err)
	scenariotest.OK(t, previous.DownTo(ctx, 1))
	scenariotest.Checkpoint(t, ctx, previous, 1)
	scenariotest.Checkpoint(t, ctx, accounts, 1)
	scenariotest.OK(t, previous.Down(ctx, 1))
	scenariotest.Checkpoint(t, ctx, previous, 0)
	scenariotest.Checkpoint(t, ctx, accounts, 1)
	var tables int
	scenariotest.OK(t, db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type='table' AND name='invoices'").Scan(&tables))
	if tables != 0 {
		t.Fatal("rolling the billing group back to zero left its invoices table")
	}
}
