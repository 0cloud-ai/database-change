package scenario_test

import (
	"testing"

	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

func TestRejectRollbackThatDeletesDifferentData(t *testing.T) {
	ctx := scenariotest.Context(t)
	want := []string{"migration 2 has non-inverse DML on main.invoices"}

	offline := scenariotest.Runner(t, ".", "billing", nil)
	scenariotest.ErrorContains(t, offline.Validate(ctx), want...)

	db, filename := scenariotest.SQLite(t)
	online := scenariotest.Runner(t, ".", "billing", db)
	scenariotest.ErrorContains(t, online.Up(ctx, 0), want...)
	scenariotest.DatabaseNotCreated(t, filename)
}
