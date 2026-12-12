package scenario_test

import (
	"strings"
	"testing"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

func TestRepairInterruptedMultiStatementDDL(t *testing.T) {
	ctx := scenariotest.Context(t)
	db := scenariotest.ServerDB(t, dbchange.MySQL)
	runner := scenariotest.Runner(t, ".", "repair_partial", db)
	scenariotest.OK(t, runner.Up(ctx, 1))
	repair := dbchange.Command{Action: "repair"}
	for _, tc := range []struct {
		direction     string
		before, after int64
		historySQL    string
	}{
		{"up", 1, 2, "INSERT INTO _dbchange_migration_history"},
		{"down", 2, 1, "DELETE FROM _dbchange_migration_history"},
	} {
		plan, err := dbchange.PlanCommand(ctx, dbchange.Command{Action: tc.direction, Steps: 1}, runner)
		scenariotest.OK(t, err)
		if len(plan.Groups) != 1 {
			t.Fatalf("expected one group for %s: %+v", tc.direction, plan.Groups)
		}
		batches := plan.Groups[0].Batches
		// Simulate a crash after the journal commits and just one ALTER runs.
		if len(batches) < 3 || len(batches[len(batches)-3].Operations) != 1 {
			t.Fatalf("missing journal batch for %s: %+v", tc.direction, batches)
		}
		journal := batches[len(batches)-3].Operations[0]
		ddl := batches[len(batches)-2]
		if !strings.Contains(journal.SQL, "INSERT INTO _dbchange_journal") || ddl.Transactional || len(ddl.Operations) != 2 {
			t.Fatalf("unexpected MySQL batches: %+v", batches)
		}
		_, err = db.ExecContext(ctx, journal.SQL, journal.Args...)
		scenariotest.OK(t, err)
		_, err = db.ExecContext(ctx, ddl.Operations[0].SQL)
		scenariotest.OK(t, err)
		_, err = dbchange.PlanCommand(ctx, repair, runner)
		scenariotest.ErrorContains(t, err, "between journal states")
		_, err = dbchange.ExecuteCommand(ctx, repair, runner)
		scenariotest.ErrorContains(t, err, "between journal states")
		state := scenariotest.Checkpoint(t, ctx, runner, tc.before)
		if state.Journal == nil || state.Journal.Direction != tc.direction || state.Journal.Version != 2 {
			t.Fatalf("lost interrupted migration: %+v", state)
		}

		_, err = db.ExecContext(ctx, ddl.Operations[1].SQL)
		scenariotest.OK(t, err)
		p, err := dbchange.PlanCommand(ctx, repair, runner)
		scenariotest.OK(t, err)
		if len(p.Groups) != 1 {
			t.Fatalf("expected one group for repair: %+v", p.Groups)
		}
		group := p.Groups[0]
		if group.FromVersion != tc.before || group.ToVersion != tc.after || len(group.Batches) != 1 || !group.Batches[0].Transactional {
			t.Fatalf("unexpected repair plan: %+v", group)
		}
		ops := group.Batches[0].Operations
		if len(ops) != 2 || !strings.Contains(ops[0].SQL, tc.historySQL) || !strings.Contains(ops[1].SQL, "DELETE FROM _dbchange_journal") {
			t.Fatalf("repair operations: %+v", ops)
		}
		if scenariotest.Checkpoint(t, ctx, runner, tc.before).Journal == nil {
			t.Fatal("preview cleared the journal")
		}
		_, err = dbchange.ExecuteCommand(ctx, repair, runner)
		scenariotest.OK(t, err)
		state = scenariotest.Checkpoint(t, ctx, runner, tc.after)
		if state.Mismatch != "" || state.Journal != nil {
			t.Fatalf("inconsistent history after repair: %+v", state)
		}
	}
	scenariotest.OK(t, runner.Down(ctx, 1))
}
