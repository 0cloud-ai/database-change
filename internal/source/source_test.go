package source

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/0cloud-ai/database-change/internal/model"
)

func entry(text string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(text)} }

func TestReadConfig(t *testing.T) {
	for _, test := range []struct {
		name, file, json string
		want             Config
		wantError        string
	}{
		{name: "default", want: Config{Dialect: model.Postgres}},
		{name: "DDL only with default dialect", file: "group.json", json: "{\"disableDml\":true}", want: Config{Dialect: model.Postgres, DisableDML: true}},
		{name: "configured", file: "group.json", json: "{\"dialect\":\"mysql\",\"disableDml\":false}", want: Config{Dialect: model.MySQL}},
		{name: "legacy", file: "collection.json", json: "{\"dialect\":\"sqlite\"}", want: Config{Dialect: model.SQLite}},
		{name: "unknown dialect", file: "group.json", json: "{\"dialect\":\"unknown\"}", wantError: "unsupported SQL dialect"},
		{name: "incorrect type", file: "group.json", json: "{\"disableDml\":\"true\"}", wantError: "cannot unmarshal"},
		{name: "unknown field", file: "group.json", json: "{\"disableDMLs\":true}", wantError: "unknown field"},
		{name: "null object", file: "group.json", json: "null", wantError: "one JSON object"},
		{name: "trailing input", file: "group.json", json: "{} {}", wantError: "one JSON object"},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := fstest.MapFS{}
			if test.file != "" {
				files["billing/"+test.file] = entry(test.json)
			}
			got, err := ReadConfig(files, "billing")
			if test.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
					t.Fatalf("expected %q, got %v", test.wantError, err)
				}
				return
			}
			if err != nil || got != test.want {
				t.Fatalf("ReadConfig = %+v, %v, want %+v", got, err, test.want)
			}
		})
	}
}

func TestDiscover(t *testing.T) {
	files := fstest.MapFS{
		"migrations/accounts/ddl/accounts.sql":        entry(""),
		"migrations/billing/changes/1_initial.up.sql": entry(""),
		"migrations/notes/archive/ddl/a.sql":          entry(""),
	}
	for _, test := range []struct {
		dir   string
		batch bool
		want  []string
	}{
		{"migrations", true, []string{"migrations/accounts", "migrations/billing"}},
		{"migrations/billing", false, []string{"migrations/billing"}},
	} {
		got, batch, err := Discover(files, test.dir)
		if err != nil || batch != test.batch || !slices.Equal(got, test.want) {
			t.Fatalf("Discover(%s) = %v, %v, %v", test.dir, got, batch, err)
		}
	}
	files["migrations/ddl/main.sql"] = entry("")
	if _, _, err := Discover(files, "migrations"); err == nil || !strings.Contains(err.Error(), "child groups") {
		t.Fatalf("accepted mixed migration directory: %v", err)
	}
}

func TestChangesSortAndPair(t *testing.T) {
	const dir = "billing/changes/"
	const up = "CREATE TABLE invoices (id integer PRIMARY KEY);"
	const down = "DROP TABLE invoices;"
	files := fstest.MapFS{
		dir + "10_add.up.sql":       entry(up),
		dir + "10_add.down.sql":     entry(down),
		dir + "0002_start.up.sql":   entry(up),
		dir + "0002_start.down.sql": entry(down),
	}
	changes, err := Changes(files, "billing", model.Postgres)
	if err != nil || len(changes) != 2 || changes[0].Version != 2 || changes[1].Version != 10 {
		t.Fatalf("unexpected changes: %#v, %v", changes, err)
	}
	if changes[0].Up.Text != up || changes[0].Up.SHA == changes[0].Down.SHA {
		t.Fatal("script contents and direction-specific hashes must be retained")
	}
	files[dir+"2_start.up.sql"] = entry(up)
	if _, err = Changes(files, "billing", model.Postgres); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("accepted a duplicate numeric version: %v", err)
	}
	delete(files, dir+"2_start.up.sql")
	delete(files, dir+"10_add.down.sql")
	if _, err = Changes(files, "billing", model.Postgres); err == nil || !strings.Contains(err.Error(), "up and down") {
		t.Fatalf("accepted an unpaired version: %v", err)
	}
}

func TestDisableDML(t *testing.T) {
	const prefix = "billing/"
	for _, dialect := range []model.Dialect{model.Postgres, model.MySQL, model.SQLite} {
		t.Run(string(dialect), func(t *testing.T) {
			create := "CREATE TABLE invoices (id integer PRIMARY KEY);"
			files := fstest.MapFS{
				prefix + "group.json":                 entry("{\"dialect\":\"" + string(dialect) + "\",\"disableDml\":true}"),
				prefix + "ddl/invoices.sql":           entry(create),
				prefix + "changes/1_initial.up.sql":   entry(create),
				prefix + "changes/1_initial.down.sql": entry("DROP TABLE invoices;"),
			}
			if _, err := Load(context.Background(), files, "billing"); err != nil {
				t.Fatal(err)
			}
			files[prefix+"changes/2_seed.up.sql"] = entry("INSERT INTO invoices(id) VALUES (1);")
			files[prefix+"changes/2_seed.down.sql"] = entry("DELETE FROM invoices WHERE id=1;")
			if _, err := Load(context.Background(), files, "billing"); err == nil || !strings.Contains(err.Error(), "2_seed.up.sql:1: disableDml") {
				t.Fatalf("expected up DML rejection, got %v", err)
			}
			files[prefix+"changes/2_seed.up.sql"] = entry("CREATE INDEX ix on invoices(id);")
			if _, err := Load(context.Background(), files, "billing"); err == nil || !strings.Contains(err.Error(), "2_seed.down.sql:1: disableDml") {
				t.Fatalf("expected down DML rejection, got %v", err)
			}
			files[prefix+"group.json"] = entry("{\"dialect\":\"" + string(dialect) + "\",\"disableDml\":false}")
			files[prefix+"changes/2_seed.up.sql"] = entry("INSERT INTO invoices(id) VALUES (1);")
			if _, err := Load(context.Background(), files, "billing"); err != nil {
				t.Fatal(err)
			}
		})
	}
}
