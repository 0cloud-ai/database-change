package scenario_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

// Decode the public JSON independently, as a CD client would. This fixture
// uses only SQLite DDL, ownership checks and migration metadata.
type batch struct {
	Transactional bool `json:"transactional"`
	Operations    []struct {
		Kind          string `json:"kind"`
		SQL           string `json:"sql"`
		Args          []any  `json:"args"`
		ExpectedOwner string `json:"expected_owner"`
		ExpectedRows  int64  `json:"expected_affected_rows"`
	} `json:"operations"`
}

func replay(t *testing.T, ctx context.Context, db *sql.DB, data []byte) {
	t.Helper()
	var plan struct {
		FormatVersion int     `json:"format_version"`
		Bootstrap     []batch `json:"bootstrap"`
		Groups        []struct {
			Batches []batch `json:"batches"`
		} `json:"groups"`
	}
	scenariotest.OK(t, json.Unmarshal(data, &plan))
	if plan.FormatVersion != 1 || len(plan.Groups) != 1 || len(plan.Groups[0].Batches) != 1 {
		t.Fatalf("unexpected SQLite plan: %s", data)
	}
	for _, b := range append(plan.Bootstrap, plan.Groups[0].Batches...) {
		if !b.Transactional {
			t.Fatal("expected a transactional SQLite batch")
		}
		tx, err := db.BeginTx(ctx, nil)
		scenariotest.OK(t, err)
		defer tx.Rollback()
		for _, op := range b.Operations {
			if op.Kind == "check_owner" {
				var owner string
				scenariotest.OK(t, tx.QueryRowContext(ctx, op.SQL, op.Args...).Scan(&owner))
				if owner != op.ExpectedOwner || owner != "billing" {
					t.Fatalf("ownership check returned %q, expected %q", owner, op.ExpectedOwner)
				}
				continue
			}
			if op.Kind != "metadata" && op.Kind != "migration" {
				t.Fatalf("unexpected operation: %s", op.Kind)
			}
			for i, arg := range op.Args {
				if value, ok := arg.(map[string]any); ok {
					if value["runtime"] != "utc_rfc3339" {
						t.Fatalf("unknown runtime parameter: %v", value)
					}
					op.Args[i] = time.Now().UTC().Format(time.RFC3339Nano)
				}
			}
			result, err := tx.ExecContext(ctx, op.SQL, op.Args...)
			scenariotest.OK(t, err)
			if op.ExpectedRows != 0 {
				rows, err := result.RowsAffected()
				scenariotest.OK(t, err)
				if rows != op.ExpectedRows {
					t.Fatalf("%s affected %d rows, expected %d", op.SQL, rows, op.ExpectedRows)
				}
			}
		}
		scenariotest.OK(t, tx.Commit())
	}
}

func TestCDReplaysUpgradeAndRollback(t *testing.T) {
	ctx := scenariotest.Context(t)
	db, _ := scenariotest.SQLite(t)
	runner := scenariotest.Runner(t, ".", "billing", db)
	for _, tc := range []struct {
		action           string
		steps            int
		from, to         int64
		columns, history int
	}{
		{"migrate", 0, 0, 8, 2, 2},
		{"down", 1, 8, 1, 1, 1},
		{"up", 1, 1, 8, 2, 2},
	} {
		cmd := dbchange.Command{Action: tc.action, Steps: tc.steps}
		p, err := dbchange.PlanCommand(ctx, cmd, runner)
		scenariotest.OK(t, err)
		if len(p.Groups) != 1 || p.Groups[0].FromVersion != tc.from || p.Groups[0].ToVersion != tc.to ||
			p.Groups[0].State.Checkpoint() != tc.from || (len(p.Bootstrap) > 0) != (tc.from == 0) {
			t.Fatalf("unexpected plan for %s: %+v", tc.action, p)
		}
		scenariotest.Checkpoint(t, ctx, runner, tc.from)
		data, err := json.Marshal(p)
		scenariotest.OK(t, err)
		replay(t, ctx, db, data)
		state := scenariotest.Checkpoint(t, ctx, runner, tc.to)
		if state.Mismatch != "" || len(state.Applied) != tc.history {
			t.Fatalf("history after %s: %+v", tc.action, state)
		}
		status, err := dbchange.TableStatus(ctx, "invoices", runner)
		scenariotest.OK(t, err)
		if status.Group != "billing" || status.Checkpoint != tc.to {
			t.Fatalf("table status after %s: %+v", tc.action, status)
		}
		schema, err := runner.Inspect(ctx, []string{"invoices"})
		scenariotest.OK(t, err)
		if len(schema.Tables) != 1 || len(schema.Tables[0].Columns) != tc.columns {
			t.Fatalf("live schema after %s: %+v", tc.action, schema)
		}
	}
	// A direct archived rollback must be able to use the CD-written SQL and hashes.
	target := int64(1)
	_, err := dbchange.ExecuteCommand(ctx, dbchange.Command{Action: "migrate", Target: &target}, runner)
	scenariotest.OK(t, err)
	scenariotest.Checkpoint(t, ctx, runner, 1)
	missing := int64(2)
	cmd := dbchange.Command{Action: "migrate", Target: &missing}
	_, err = dbchange.PlanCommand(ctx, cmd, runner)
	scenariotest.ErrorContains(t, err, "version 2 is missing from local changes")
	_, err = dbchange.ExecuteCommand(ctx, cmd, runner)
	scenariotest.ErrorContains(t, err, "version 2 is missing from local changes")
	scenariotest.Checkpoint(t, ctx, runner, 1)
}
