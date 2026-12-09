package scenario_test

import (
	"testing"

	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

func TestRejectUnsupportedDataWrite(t *testing.T) {
	ctx := scenariotest.Context(t)
	want := []string{"0002_seed.up.sql: line 1", "unsupported or statically irreversible operation"}

	offline := scenariotest.Runner(t, ".", "billing", nil)
	scenariotest.ErrorContains(t, offline.Validate(ctx), want...)

	db, filename := scenariotest.SQLite(t)
	online := scenariotest.Runner(t, ".", "billing", db)
	scenariotest.ErrorContains(t, online.Up(ctx, 0), want...)
	scenariotest.DatabaseNotCreated(t, filename)
}
