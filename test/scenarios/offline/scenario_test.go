package scenario_test

import (
	"testing"

	dbchange "github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/test/scenarios/internal/scenariotest"
)

func TestValidateAndInspectWithoutDatabase(t *testing.T) {
	ctx := scenariotest.Context(t)
	var runners []*dbchange.Runner
	for _, dialect := range []dbchange.Dialect{dbchange.Postgres, dbchange.MySQL, dbchange.SQLite} {
		group := string(dialect)
		runner := scenariotest.Runner(t, ".", group, nil)
		runners = append(runners, runner)
		schema, err := runner.Schema(ctx)
		scenariotest.OK(t, err)
		if schema.Dialect != dialect || schema.Group != group || len(schema.Tables) != 1 ||
			schema.Tables[0].Name.Table != "events" {
			t.Fatalf("unexpected offline schema for %s: %+v", group, schema)
		}
		scenariotest.ErrorContains(t, runner.Up(ctx, 0), "this command requires a database connection")
	}
	scenariotest.OK(t, dbchange.ValidateAll(ctx, runners...))
}
