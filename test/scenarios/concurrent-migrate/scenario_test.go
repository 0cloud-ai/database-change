package scenario_test

import (
	"testing"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

func TestTwoDeploymentsApplyOneSeed(t *testing.T) {
	ctx := scenariotest.Context(t)
	first, file := scenariotest.SQLite(t)
	second := scenariotest.DB(t, dbchange.SQLite, file)
	runners := []*dbchange.Runner{
		scenariotest.Runner(t, ".", "jobs", first),
		scenariotest.Runner(t, ".", "jobs", second),
	}
	cmd := dbchange.Command{Action: "migrate"}
	for _, runner := range runners {
		p, err := dbchange.PlanCommand(ctx, cmd, runner)
		scenariotest.OK(t, err)
		if len(p.Groups) != 1 || p.Groups[0].FromVersion != 0 || p.Groups[0].ToVersion != 2 {
			t.Fatalf("expected both deployments to see the same pending versions: %+v", p)
		}
	}

	type outcome struct {
		results []dbchange.GroupResult
		err     error
	}
	start := make(chan struct{})
	done := make(chan outcome, len(runners))
	for _, runner := range runners {
		go func() {
			<-start
			results, err := dbchange.ExecuteCommand(ctx, cmd, runner)
			done <- outcome{results, err}
		}()
	}
	close(start)
	directions := map[string]int{}
	for range runners {
		out := <-done
		scenariotest.OK(t, out.err)
		if len(out.results) != 1 || out.results[0].ToVersion != 2 {
			t.Fatalf("unexpected result: %+v", out.results)
		}
		directions[out.results[0].Direction]++
	}
	if directions["up"] != 1 || directions["none"] != 1 {
		t.Fatalf("directions = %v", directions)
	}
	state := scenariotest.Checkpoint(t, ctx, runners[0], 2)
	if len(state.Applied) != 2 || state.Mismatch != "" {
		t.Fatalf("unexpected history: %+v", state)
	}
	var rows int
	scenariotest.OK(t, first.QueryRowContext(ctx, "SELECT count(*) FROM jobs WHERE id=42").Scan(&rows))
	if rows != 1 {
		t.Fatalf("seed row count = %d", rows)
	}
}
