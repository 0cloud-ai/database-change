package model

import (
	"strings"
	"testing"
)

func applyScript(t *testing.T, schema Schema, dialect Dialect, sql string) {
	t.Helper()
	statements, err := Parse(dialect, sql)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range statements {
		if _, err := schema.Apply(dialect, stmt); err != nil {
			t.Fatalf("%s: %v", stmt.SQL, err)
		}
	}
}

func TestParsePreservesStatementBoundaries(t *testing.T) {
	sql := "/* ignored; /* nested; */ */\nCREATE TABLE example (id integer PRIMARY KEY, note text DEFAULT 'a;b');\n-- comment;\nDROP TABLE example;"
	statements, err := Parse(Postgres, sql)
	if err != nil || len(statements) != 2 {
		t.Fatalf("statements = %+v, %v", statements, err)
	}
	if statements[0].Line != 2 || statements[1].Line != 4 || !strings.Contains(statements[0].SQL, "'a;b'") {
		t.Fatalf("unexpected statement boundaries: %+v", statements)
	}
	if _, err := Parse(MySQL, "/*!50100 DROP TABLE hidden */;"); err == nil {
		t.Fatal("accepted an executable MySQL comment")
	}
	if _, err := Parse(SQLite, "SELECT 'unfinished"); err == nil {
		t.Fatal("accepted an unterminated string")
	}
}

func TestSchemaRoundTrip(t *testing.T) {
	before := Schema{}
	applyScript(t, before, Postgres,
		"CREATE TABLE public.accounts (id integer PRIMARY KEY); CREATE INDEX ix_accounts ON public.accounts(id);")
	after := before.Clone()
	applyScript(t, after, Postgres, "ALTER TABLE public.accounts ADD COLUMN label text NOT NULL DEFAULT 'pending';")
	if err := after.Diff(before); err == nil || !strings.Contains(err.Error(), "column label") {
		t.Fatalf("expected a new column in the diff, got %v", err)
	}
	applyScript(t, after, Postgres, "ALTER TABLE public.accounts DROP COLUMN label;")
	if err := after.Diff(before); err != nil {
		t.Fatal(err)
	}
	statements, err := Parse(Postgres, "ALTER TABLE public.accounts DROP COLUMN unknown;")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = after.Apply(Postgres, statements[0]); err == nil {
		t.Fatal("accepted dropping an unknown column")
	}
}

func TestSeedEffectsMatchFirstWrite(t *testing.T) {
	schema := Schema{}
	applyScript(t, schema, SQLite, "CREATE TABLE statuses (id integer PRIMARY KEY, label text);")
	parse := func(sql string) *Effect {
		t.Helper()
		statements, err := Parse(SQLite, sql)
		if err != nil || len(statements) != 1 {
			t.Fatalf("parse = %v, %v", statements, err)
		}
		effect, err := schema.Apply(SQLite, statements[0])
		if err != nil {
			t.Fatal(err)
		}
		return effect
	}
	insert := parse("INSERT INTO statuses(id,label) VALUES (1,'ready');")
	matching := parse("DELETE FROM statuses WHERE label='ready' AND id=1;")
	wrong := parse("DELETE FROM statuses WHERE id=1 AND label='other';")
	if !insert.Opposite(matching) || insert.Opposite(wrong) {
		t.Fatal("the exact inverse must match every written value")
	}
}
