package scenario_test

import (
	"testing"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

func TestParentAndChildShareOneCheckpoint(t *testing.T) {
	ctx := scenariotest.Context(t)
	db, _ := scenariotest.SQLite(t)
	runner := scenariotest.Runner(t, ".", "orders", db)
	scenariotest.OK(t, runner.Up(ctx, 1))
	// The second seed INSERT will hit a duplicate key after the first succeeds.
	_, err := db.ExecContext(ctx, "INSERT INTO orders(id) VALUES (99)")
	scenariotest.OK(t, err)
	_, err = db.ExecContext(ctx, "INSERT INTO items(id, order_id) VALUES (42, 99)")
	scenariotest.OK(t, err)
	scenariotest.ErrorContains(t, runner.Up(ctx, 0), "0002_seed.up.sql:2", "UNIQUE constraint failed")
	scenariotest.Checkpoint(t, ctx, runner, 1)
	var count int
	scenariotest.OK(t, db.QueryRowContext(ctx, "SELECT count(*) FROM orders WHERE id=7").Scan(&count))
	if count != 0 {
		t.Fatal("failed seed left the parent row committed")
	}
	_, err = db.ExecContext(ctx, "UPDATE items SET id=100 WHERE id=42 AND order_id=99")
	scenariotest.OK(t, err)
	scenariotest.OK(t, runner.Up(ctx, 0))
	for _, table := range []string{"orders", "items"} {
		status, err := dbchange.TableStatus(ctx, table, runner)
		scenariotest.OK(t, err)
		if status.Group != "orders" || status.Checkpoint != 2 || len(status.Applied) != 2 {
			t.Fatalf("unexpected status for %s: %+v", table, status)
		}
	}
	scenariotest.OK(t, runner.Down(ctx, 1))
	scenariotest.Checkpoint(t, ctx, runner, 1)
	scenariotest.OK(t, db.QueryRowContext(ctx, "SELECT count(*) FROM orders").Scan(&count))
	if count != 1 {
		t.Fatalf("unexpected order count after rollback: %d", count)
	}
	var parent, child int
	scenariotest.OK(t, db.QueryRowContext(ctx, "SELECT id FROM orders").Scan(&parent))
	scenariotest.OK(t, db.QueryRowContext(ctx, "SELECT id FROM items WHERE order_id=99").Scan(&child))
	if parent != 99 || child != 100 {
		t.Fatalf("unexpected rows after rollback: %d, %d", parent, child)
	}
	scenariotest.OK(t, db.QueryRowContext(ctx, "SELECT count(*) FROM items").Scan(&count))
	if count != 1 {
		t.Fatalf("unexpected item count after rollback: %d", count)
	}
}
