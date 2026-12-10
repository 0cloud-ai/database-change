package scenario_test

import (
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
