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

func TestExportPlansLeavesDatabaseUntouched(t *testing.T) {
	ctx := scenariotest.Context(t)
	db := scenariotest.DB(t, dbchange.SQLite, filepath.Join(t.TempDir(), "shared.sqlite"))
	accounts := scenariotest.Runner(t, ".", "accounts", db)
	billing := scenariotest.Runner(t, ".", "billing", db)
	previous := scenariotest.Runner(t, "previous-release", "billing", db)

	plans, err := dbchange.ExportPlans(ctx, dbchange.ExportOptions{Direction: dbchange.Upward}, accounts, billing)
	scenariotest.OK(t, err)
	if len(plans) != 2 || plans[0].Group != "accounts" || plans[0].ToVersion != 1 ||
		plans[1].Group != "billing" || plans[1].FromVersion != 0 || plans[1].ToVersion != 3 ||
		len(plans[1].Migrations) != 3 || plans[1].Migrations[2].Statements[0].ExpectedAffectedRows != 1 {
		t.Fatalf("unexpected upgrade plans: %+v", plans)
	}
	var tables int
	scenariotest.OK(t, db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type='table'").Scan(&tables))
	if tables != 0 {
		t.Fatalf("export created %d tables", tables)
	}
	scenariotest.OK(t, billing.Up(ctx, 0))

	target := int64(1)
	plans, err = dbchange.ExportPlans(ctx, dbchange.ExportOptions{
		Direction: dbchange.Downward, ToVersion: &target,
	}, previous)
	scenariotest.OK(t, err)
	if len(plans) != 1 || plans[0].FromVersion != 3 || plans[0].ToVersion != 1 || len(plans[0].Migrations) != 2 {
		t.Fatalf("unexpected rollback plans: %+v", plans)
	}
	first, second := plans[0].Migrations[0], plans[0].Migrations[1]
	if first.Version != 3 || first.File != "archive/3.down.sql" || first.Statements[0].ExpectedAffectedRows != 1 ||
		second.Version != 2 || second.File != "archive/2.down.sql" || second.Statements[0].ExpectedAffectedRows != 0 {
		t.Fatalf("unexpected archived SQL: %+v, %+v", first, second)
	}
	scenariotest.Checkpoint(t, ctx, billing, 3)
	var status string
	scenariotest.OK(t, db.QueryRowContext(ctx, "SELECT status FROM invoices WHERE id=1").Scan(&status))
	if status != "ready" {
		t.Fatalf("export changed application data: %s", status)
	}
}

func TestMigrateGroupsToIndependentTargets(t *testing.T) {
	ctx := scenariotest.Context(t)
	db := scenariotest.DB(t, dbchange.SQLite, filepath.Join(t.TempDir(), "shared.sqlite"))
	accounts := scenariotest.Runner(t, ".", "accounts", db)
	billing := scenariotest.Runner(t, ".", "billing", db)
	previous := scenariotest.Runner(t, "previous-release", "billing", db)

	target := int64(2)
	scenariotest.OK(t, dbchange.MigrateAll(ctx, &target, billing))
	scenariotest.Checkpoint(t, ctx, billing, 2)

	opts := dbchange.ExportOptions{Direction: dbchange.Automatic}
	plans, err := dbchange.ExportPlans(ctx, opts, accounts, previous)
	scenariotest.OK(t, err)
	if len(plans) != 2 || plans[0].Direction != dbchange.Upward || plans[1].Direction != dbchange.Downward ||
		len(plans[1].Migrations) != 1 || plans[1].Migrations[0].File != "archive/2.down.sql" {
		t.Fatalf("expected independent directions: %+v", plans)
	}
	scenariotest.OK(t, dbchange.MigrateAll(ctx, nil, accounts, previous))
	scenariotest.Checkpoint(t, ctx, accounts, 1)
	scenariotest.Checkpoint(t, ctx, previous, 1)
	scenariotest.OK(t, dbchange.MigrateAll(ctx, nil, accounts, previous))
	scenariotest.Checkpoint(t, ctx, previous, 1)

	missing := int64(9)
	scenariotest.ErrorContains(t, dbchange.MigrateAll(ctx, &missing, billing), "version 9 is missing from local changes")
	scenariotest.Checkpoint(t, ctx, billing, 1)
}

func TestOldReleaseRejectsDamagedArchive(t *testing.T) {
	ctx := scenariotest.Context(t)
	db, _ := scenariotest.SQLite(t)
	current := scenariotest.Runner(t, ".", "billing", db)
	previous := scenariotest.Runner(t, "previous-release", "billing", db)
	scenariotest.OK(t, current.Up(ctx, 0))
	// Version 3 would run first. Corrupting version 2 must stop the whole rollback.
	_, err := db.ExecContext(ctx, "UPDATE _dbchange_migration_history SET down_sql='DROP TABLE invoices;' WHERE group_id='billing' AND version=2")
	scenariotest.OK(t, err)
	cmd := dbchange.Command{Action: "migrate"}
	_, err = dbchange.PlanCommand(ctx, cmd, previous)
	scenariotest.ErrorContains(t, err, "archive checksum mismatch for 2 down")
	_, err = dbchange.ExecuteCommand(ctx, cmd, previous)
	scenariotest.ErrorContains(t, err, "archive checksum mismatch for 2 down")
	scenariotest.Checkpoint(t, ctx, current, 3)
	var status string
	scenariotest.OK(t, db.QueryRowContext(ctx, "SELECT status FROM invoices WHERE id=1").Scan(&status))
	if status != "ready" {
		t.Fatalf("rejected rollback changed the seed: %s", status)
	}
}
