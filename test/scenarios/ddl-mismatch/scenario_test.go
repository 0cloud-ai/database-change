package scenario_test

import (
	"testing"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

func TestRejectSchemaMismatch(t *testing.T) {
	ctx := scenariotest.Context(t)
	want := []string{"changes and ddl disagree", "main.invoices column status"}

	offline := scenariotest.Runner(t, ".", "billing", nil)
	scenariotest.ErrorContains(t, offline.Validate(ctx), want...)

	db, filename := scenariotest.SQLite(t)
	online := scenariotest.Runner(t, ".", "billing", db)
	scenariotest.ErrorContains(t, online.Up(ctx, 0), want...)
	cmd := dbchange.Command{Action: "migrate"}
	_, err := dbchange.PlanCommand(ctx, cmd, online)
	scenariotest.ErrorContains(t, err, want...)
	_, err = dbchange.ExecuteCommand(ctx, cmd, online)
	scenariotest.ErrorContains(t, err, want...)
	scenariotest.DatabaseNotCreated(t, filename)
}
