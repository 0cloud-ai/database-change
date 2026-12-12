package scenario_test

import (
	"testing"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

func TestResumeAfterMiddleGroupFails(t *testing.T) {
	ctx := scenariotest.Context(t)
	db, _ := scenariotest.SQLite(t)
	accounts := scenariotest.Runner(t, ".", "accounts", db)
	billing := scenariotest.Runner(t, ".", "billing", db)
	reports := scenariotest.Runner(t, ".", "reports", db)
	cmd := dbchange.Command{Action: "migrate"}

	// An unmanaged table passes metadata preflight but collides with CREATE TABLE.
	_, err := db.ExecContext(ctx, "CREATE TABLE billing (legacy text)")
	scenariotest.OK(t, err)
	results, err := dbchange.ExecuteCommand(ctx, cmd, accounts, billing, reports)
	scenariotest.ErrorContains(t, err, "group billing", "already exists", "unstarted: reports")
	if len(results) != 1 || results[0].Group != "accounts" || results[0].ToVersion != 1 {
		t.Fatalf("completed groups = %+v", results)
	}
	before := scenariotest.Checkpoint(t, ctx, accounts, 1)
	scenariotest.Checkpoint(t, ctx, billing, 0)
	scenariotest.Checkpoint(t, ctx, reports, 0)
	_, err = dbchange.TableStatus(ctx, "billing", billing)
	scenariotest.ErrorContains(t, err, "no registered migration group")

	_, err = db.ExecContext(ctx, "ALTER TABLE billing RENAME TO legacy_billing")
	scenariotest.OK(t, err)
	results, err = dbchange.ExecuteCommand(ctx, cmd, accounts, billing, reports)
	scenariotest.OK(t, err)
	if len(results) != 3 || results[0].Direction != "none" || results[1].Direction != "up" || results[2].Direction != "up" {
		t.Fatalf("retry directions = %+v", results)
	}
	after := scenariotest.Checkpoint(t, ctx, accounts, 1)
	if len(after.Applied) != 1 || after.Applied[0] != before.Applied[0] {
		t.Fatal("retry rewrote the completed group's history")
	}
	scenariotest.Checkpoint(t, ctx, billing, 1)
	scenariotest.Checkpoint(t, ctx, reports, 1)
	status, err := dbchange.TableStatus(ctx, "main.billing", accounts, billing, reports)
	scenariotest.OK(t, err)
	if status.Group != "billing" || status.Checkpoint != 1 {
		t.Fatalf("unexpected table status: %+v", status)
	}
	_, err = dbchange.TableStatus(ctx, "billing", accounts)
	scenariotest.ErrorContains(t, err, "group billing outside the selected directory")
}

func TestLastGroupDriftBlocksEntireBatch(t *testing.T) {
	ctx := scenariotest.Context(t)
	db, _ := scenariotest.SQLite(t)
	accounts := scenariotest.Runner(t, ".", "accounts", db)
	reports := scenariotest.Runner(t, ".", "reports", db)
	scenariotest.OK(t, reports.Up(ctx, 0))
	_, err := db.ExecContext(ctx, "UPDATE _dbchange_migration_history SET down_sha='edited' WHERE group_id='reports'")
	scenariotest.OK(t, err)
	cmd := dbchange.Command{Action: "up"}
	_, err = dbchange.PlanCommand(ctx, cmd, accounts, reports)
	scenariotest.ErrorContains(t, err, "group reports", "history differs")
	results, err := dbchange.ExecuteCommand(ctx, cmd, accounts, reports)
	scenariotest.ErrorContains(t, err, "group reports", "history differs")
	if len(results) != 0 {
		t.Fatalf("groups committed before preflight finished: %+v", results)
	}
	scenariotest.Checkpoint(t, ctx, accounts, 0)
	var count int
	scenariotest.OK(t, db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name='accounts'").Scan(&count))
	if count != 0 {
		t.Fatal("preflight failure left an accounts table")
	}
}
