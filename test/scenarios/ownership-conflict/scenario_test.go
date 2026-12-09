package scenario_test

import (
	"path/filepath"
	"testing"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

func TestRejectOverlappingTableOwnership(t *testing.T) {
	ctx := scenariotest.Context(t)
	db := scenariotest.DB(t, dbchange.SQLite, filepath.Join(t.TempDir(), "shared.sqlite"))
	accounts := scenariotest.Runner(t, ".", "accounts", db)
	billing := scenariotest.Runner(t, ".", "billing", db)

	scenariotest.OK(t, dbchange.ValidateAll(ctx, accounts, billing))
	_, err := dbchange.Plans(ctx, dbchange.Upward, 0, accounts, billing)
	scenariotest.ErrorContains(t, err, "table main.invoices appears in both accounts and billing")
	scenariotest.Checkpoint(t, ctx, accounts, 0)
	scenariotest.Checkpoint(t, ctx, billing, 0)

	scenariotest.OK(t, accounts.Up(ctx, 0))
	scenariotest.ErrorContains(t, billing.Up(ctx, 0), "table main.invoices belongs to migration group accounts")
	scenariotest.Checkpoint(t, ctx, accounts, 1)
	state := scenariotest.Checkpoint(t, ctx, billing, 0)
	if len(state.Applied) != 0 {
		t.Fatalf("conflicting group recorded migrations: %+v", state.Applied)
	}
}
