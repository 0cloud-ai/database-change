package scenario_test

import (
	"path/filepath"
	"testing"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

func TestApplyAndRollBackDDLOnlyMigration(t *testing.T) {
	ctx := scenariotest.Context(t)
	db := scenariotest.DB(t, dbchange.SQLite, filepath.Join(t.TempDir(), "billing.sqlite"))
	runner := scenariotest.Runner(t, ".", "billing", db)
	scenariotest.OK(t, runner.Validate(ctx))
	scenariotest.OK(t, runner.Up(ctx, 0))
	scenariotest.Checkpoint(t, ctx, runner, 1)
	scenariotest.OK(t, runner.Down(ctx, 1))
	scenariotest.Checkpoint(t, ctx, runner, 0)
}
