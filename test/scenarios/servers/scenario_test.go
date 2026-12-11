package scenario_test

import (
	"strings"
	"testing"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

func TestServerMigrationLifecycle(t *testing.T) {
	for _, dialect := range []dbchange.Dialect{dbchange.Postgres, dbchange.MySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			ctx := scenariotest.Context(t)
			db := scenariotest.ServerDB(t, dialect)
			runner := scenariotest.Runner(t, ".", string(dialect), db)
			scenariotest.OK(t, runner.Validate(ctx))
			scenariotest.OK(t, runner.Up(ctx, 1))
			scenariotest.Checkpoint(t, ctx, runner, 1)
			if dialect == dbchange.MySQL {
				p, err := dbchange.PlanCommand(ctx, dbchange.Command{Action: "up"}, runner)
				scenariotest.OK(t, err)
				batches := p.Groups[0].Batches
				if len(batches) != 4 || !batches[1].Transactional || batches[2].Transactional || !batches[3].Transactional ||
					!strings.Contains(batches[1].Operations[0].SQL, "INSERT INTO _dbchange_journal") ||
					!strings.Contains(batches[3].Operations[0].SQL, "INSERT INTO _dbchange_migration_history") ||
					!strings.Contains(batches[3].Operations[1].SQL, "DELETE FROM _dbchange_journal") {
					t.Fatalf("unexpected MySQL DDL plan: %+v", batches)
				}
				if state := scenariotest.Checkpoint(t, ctx, runner, 1); state.Journal != nil {
					t.Fatalf("planning wrote a journal entry: %+v", state.Journal)
				}
			}
			upgrade, err := dbchange.ExportPlans(ctx, dbchange.ExportOptions{Direction: dbchange.Upward}, runner)
			scenariotest.OK(t, err)
			if len(upgrade) != 1 || upgrade[0].Dialect != dialect || upgrade[0].FromVersion != 1 ||
				upgrade[0].ToVersion != 2 || len(upgrade[0].Migrations) != 1 || upgrade[0].Migrations[0].Version != 2 {
				t.Fatalf("unexpected SQL export: %+v", upgrade)
			}
			scenariotest.Checkpoint(t, ctx, runner, 1)
			scenariotest.OK(t, runner.Up(ctx, 0))
			scenariotest.Checkpoint(t, ctx, runner, 2)
			plan, err := runner.Plan(ctx, dbchange.Downward, 2)
			scenariotest.OK(t, err)
			scenariotest.PlanVersions(t, plan, 2, 1)
			scenariotest.OK(t, runner.Down(ctx, 2))
			scenariotest.Checkpoint(t, ctx, runner, 0)

			scenariotest.OK(t, dbchange.MigrateAll(ctx, nil, runner))
			scenariotest.Checkpoint(t, ctx, runner, 2)
			target := int64(1)
			scenariotest.OK(t, dbchange.MigrateAll(ctx, &target, runner))
			scenariotest.Checkpoint(t, ctx, runner, 1)
			target = 0
			scenariotest.OK(t, dbchange.MigrateAll(ctx, &target, runner))
			scenariotest.Checkpoint(t, ctx, runner, 0)
		})
	}
}
