package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	dbchange "github.com/0cloud-ai/database-change"
)

func TestParseMigrationOptions(t *testing.T) {
	for _, test := range []struct {
		name    string
		args    []string
		invalid bool
	}{
		{"steps", []string{"--dir", "billing", "down", "--steps", "2"}, false},
		{"archived rollback", []string{"--dir", "billing", "down", "--to", "0"}, false},
		{"both rollback selectors", []string{"--dir", "billing", "down", "--steps", "1", "--to", "3"}, true},
		{"no rollback selector", []string{"--dir", "billing", "down"}, true},
		{"no steps on rollback plan", []string{"--dir", "billing", "plan", "down"}, true},
		{"invalid limit", []string{"--dir", "billing", "up", "--steps", "0"}, true},
		{"export from zero", []string{"--dir", "billing", "up", "--emit-json", "--from", "0"}, false},
		{"from without export", []string{"--dir", "billing", "up", "--from", "0"}, true},
		{"invalid checkpoint", []string{"--dir", "billing", "up", "--emit-json", "--from", "-1"}, true},
		{"empty checkpoint", []string{"--dir", "billing", "up", "--emit-json", "--from="}, true},
		{"automatic target", []string{"--dir", "billing", "migrate"}, false},
		{"explicit zero", []string{"--dir", "billing", "migrate", "--to", "0"}, false},
		{"direction flag unnecessary", []string{"--dir", "billing", "migrate", "down"}, true},
		{"migrate requires a target instead of a step count", []string{"--dir", "billing", "migrate", "--steps", "1"}, true},
		{"adopt baseline", []string{"--dir", "billing", "adopt", "--version", "1"}, false},
		{"empty baseline", []string{"--dir", "billing", "adopt"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, _, err := parse(test.args)
			if (err != nil) != test.invalid {
				t.Fatalf("unexpected option result: %v", err)
			}
		})
	}
}

func TestMigrateExportsDirectionFromTarget(t *testing.T) {
	t.Setenv("DATABASE_URL", "unused-invalid-url")
	dir := filepath.Join("..", "..", "examples", "sqlite", "migrations", "billing")
	for _, tc := range []struct {
		name      string
		args      []string
		direction dbchange.Direction
		to        int64
		versions  []int64
	}{
		{"latest", []string{"--from", "0"}, dbchange.Upward, 2, []int64{1, 2}},
		{"upgrade to earlier target", []string{"--from", "0", "--to", "1"}, dbchange.Upward, 1, []int64{1}},
		{"rollback to zero", []string{"--from", "2", "--to", "0"}, dbchange.Downward, 0, []int64{2, 1}},
		{"already at latest", []string{"--from", "2"}, dbchange.NoChange, 2, []int64{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			args := append([]string{"--dir", dir, "migrate", "--emit-json"}, tc.args...)
			if err := run(context.Background(), args, &out); err != nil {
				t.Fatal(err)
			}
			var plan dbchange.SQLPlan
			if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
				t.Fatal(err)
			}
			if plan.Direction != tc.direction || plan.ToVersion != tc.to ||
				plan.Migrations == nil || len(plan.Migrations) != len(tc.versions) {
				t.Fatalf("unexpected migration plan: %+v", plan)
			}
			for i, m := range plan.Migrations {
				if m.Version != tc.versions[i] {
					t.Fatalf("unexpected version at position %d: %+v", i, m)
				}
			}
		})
	}
}

func TestExportSQLWithExternalCheckpoint(t *testing.T) {
	t.Setenv("DATABASE_URL", "unused-invalid-url")
	ctx := context.Background()
	dir := filepath.Join("..", "..", "examples", "sqlite", "migrations", "billing")
	for _, tc := range []struct {
		name string
		args []string
		from int64
		to   int64
		file string
	}{
		{"upgrade", []string{"up", "--from", "1"}, 1, 2, "0002_add_status.up.sql"},
		{"upgrade limit", []string{"up", "--from", "0", "--steps", "1"}, 0, 1, "0001_create_invoices.up.sql"},
		{"rollback steps", []string{"down", "--from", "2", "--steps", "1"}, 2, 1, "0002_add_status.down.sql"},
		{"rollback target", []string{"down", "--from", "2", "--to", "1"}, 2, 1, "0002_add_status.down.sql"},
		{"no pending migrations", []string{"up", "--from", "2"}, 2, 2, ""},
		{"already at target", []string{"down", "--from", "1", "--to", "1"}, 1, 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			args := append([]string{"--dir", dir}, tc.args...)
			if err := run(ctx, append(args, "--emit-json"), &out); err != nil {
				t.Fatal(err)
			}
			var plan dbchange.SQLPlan
			if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
				t.Fatal(err)
			}
			if plan.FormatVersion != 1 || plan.Group != "billing" || plan.Dialect != dbchange.SQLite ||
				plan.Direction != dbchange.Direction(tc.args[0]) || plan.FromVersion != tc.from || plan.ToVersion != tc.to {
				t.Fatalf("unexpected plan: %+v", plan)
			}
			if tc.file == "" {
				if plan.Migrations == nil || len(plan.Migrations) != 0 {
					t.Fatalf("expected an empty migrations array, got %+v", plan.Migrations)
				}
				return
			}
			if len(plan.Migrations) != 1 {
				t.Fatalf("expected one migration, got %+v", plan.Migrations)
			}
			sql, err := os.ReadFile(filepath.Join(dir, "changes", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(sql)
			m := plan.Migrations[0]
			if m.SQL != string(sql) || m.SHA256 != hex.EncodeToString(digest[:]) ||
				m.File != "billing/changes/"+tc.file || len(m.Statements) != 1 ||
				m.Statements[0].SQL != strings.TrimSuffix(strings.TrimSpace(string(sql)), ";") {
				t.Fatalf("unexpected migration: %+v", m)
			}
		})
	}

	var out bytes.Buffer
	err := run(ctx, []string{"--dir", dir, "up", "--emit-json", "--from", "9"}, &out)
	if err == nil || !strings.Contains(err.Error(), "version 9 is missing") || out.Len() != 0 {
		t.Fatalf("invalid checkpoint returned %v and output %q", err, &out)
	}
	err = run(ctx, []string{"--dir", filepath.Dir(dir), "up", "--emit-json", "--from", "0"}, &out)
	if err == nil || !strings.Contains(err.Error(), "requires a single group") || out.Len() != 0 {
		t.Fatalf("root with an external checkpoint returned %v and output %q", err, &out)
	}
	out.Reset()
	mismatch := filepath.Join("..", "..", "test", "scenarios", "ddl-mismatch", "migrations", "billing")
	err = run(ctx, []string{"--dir", mismatch, "up", "--emit-json", "--from", "0"}, &out)
	if err == nil || !strings.Contains(err.Error(), "changes and ddl disagree") || out.Len() != 0 {
		t.Fatalf("invalid source returned %v and output %q", err, &out)
	}
}

func TestOfflineCommandsUseGroupConfig(t *testing.T) {
	t.Setenv("DATABASE_URL", "intentionally-invalid-url")
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "billing")
	for file, contents := range map[string]string{
		"group.json":                   "{\"dialect\":\"sqlite\",\"disableDml\":true}",
		"ddl/invoices.sql":             "CREATE TABLE invoices(id integer PRIMARY KEY);",
		"changes/0001_create.up.sql":   "CREATE TABLE invoices(id integer PRIMARY KEY);",
		"changes/0001_create.down.sql": "DROP TABLE invoices;",
	} {
		target := filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}
	var output bytes.Buffer
	if err := run(ctx, []string{"--dir", dir, "validate"}, &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "billing: valid") {
		t.Fatalf("unexpected output: %s", &output)
	}
	output.Reset()
	if err := run(ctx, []string{"--dir", dir, "schema", "--json"}, &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "\"dialect\": \"sqlite\"") {
		t.Fatalf("unexpected output: %s", &output)
	}
	insert := filepath.Join(dir, "changes", "0002_seed.up.sql")
	if err := os.WriteFile(insert, []byte("INSERT INTO invoices(id) VALUES (1);"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "changes", "0002_seed.down.sql"), []byte("DELETE FROM invoices WHERE id=1;"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, []string{"--dir", dir, "validate"}, &output); err == nil || !strings.Contains(err.Error(), "disableDml") {
		t.Fatalf("DDL-only group accepted a seed migration: %v", err)
	}
	var usage usageError
	err := run(ctx, []string{"--dir", filepath.Dir(dir), "down", "--steps", "1"}, &output)
	if !errors.As(err, &usage) || !strings.Contains(err.Error(), "single group directory") {
		t.Fatalf("accepted a root directory for rollback: %v", err)
	}
}
