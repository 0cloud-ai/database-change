package scenario_test

import (
	"path/filepath"
	"testing"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

func TestRejectEditedAppliedMigration(t *testing.T) {
	ctx := scenariotest.Context(t)
	db := scenariotest.DB(t, dbchange.SQLite, filepath.Join(t.TempDir(), "billing.sqlite"))
	published := scenariotest.Runner(t, "published", "billing", db)
	scenariotest.OK(t, published.Up(ctx, 0))

	edited := scenariotest.Runner(t, ".", "billing", db)
	scenariotest.OK(t, edited.Validate(ctx))
	state := scenariotest.Checkpoint(t, ctx, edited, 1)
	if state.Mismatch == "" {
		t.Fatal("status failed to report the changed migration checksum")
	}
	_, err := edited.Plan(ctx, dbchange.Upward, 0)
	scenariotest.ErrorContains(t, err, "migration history differs from source at applied version 1")
	scenariotest.ErrorContains(t, edited.Up(ctx, 0), "migration history differs from source at applied version 1")
	scenariotest.ErrorContains(t, edited.Down(ctx, 1), "migration history differs from source at applied version 1")
	state = scenariotest.Checkpoint(t, ctx, published, 1)
	if state.Mismatch != "" {
		t.Fatalf("rejected operations changed the original history: %s", state.Mismatch)
	}
}
