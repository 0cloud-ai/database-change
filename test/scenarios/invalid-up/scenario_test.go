package scenario_test

import (
	"testing"

	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

func TestRejectInvalidUpgradeSQL(t *testing.T) {
	ctx := scenariotest.Context(t)
	want := []string{"0001_create.up.sql: line 1", "unfinished quoted token"}

	offline := scenariotest.Runner(t, ".", "billing", nil)
	scenariotest.ErrorContains(t, offline.Validate(ctx), want...)

	db, filename := scenariotest.SQLite(t)
	online := scenariotest.Runner(t, ".", "billing", db)
	scenariotest.ErrorContains(t, online.Up(ctx, 0), want...)
	scenariotest.DatabaseNotCreated(t, filename)
}
