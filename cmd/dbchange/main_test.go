package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	dbchange "github.com/0cloud-ai/database-change"
)

func TestParseCommandOptions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		invalid bool
	}{
		{"migrate", []string{"exec", "migrate", "--dir", "billing", "--json"}, false},
		{"rollback", []string{"plan", "down", "--to", "0", "--dir", "billing"}, false},
		{"two rollback selectors", []string{"plan", "down", "--steps", "1", "--to", "0", "--dir", "billing"}, true},
		{"missing rollback selector", []string{"plan", "down", "--dir", "billing"}, true},
		{"adopt baseline", []string{"exec", "adopt", "--version", "1", "--dir", "billing"}, false},
		{"empty baseline", []string{"plan", "adopt", "--dir", "billing"}, true},
		{"repair", []string{"plan", "repair", "--dir", "billing"}, false},
		{"status by table", []string{"status", "--table", "invoices", "--dir", "billing"}, false},
		{"step zero", []string{"exec", "up", "--steps", "0", "--dir", "billing"}, true},
		{"legacy top-level migration", []string{"migrate", "--dir", "billing"}, true},
		{"legacy export option", []string{"exec", "up", "--emit-json", "--dir", "billing"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := parse(tc.args)
			if (err != nil) != tc.invalid {
				t.Fatalf("unexpected option result: %v", err)
			}
		})
	}
}

func TestOnlinePlanIncludesHistoryWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.sqlite")
	t.Setenv("DATABASE_URL", path)
	dir := filepath.Join("..", "..", "examples", "sqlite", "migrations", "billing")
	var out bytes.Buffer
	invoke := func(args ...string) string {
		t.Helper()
		out.Reset()
		call := append([]string{"--dir", dir}, args...)
		if err := run(context.Background(), append(call, "--json"), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if err := run(context.Background(), []string{"--dir", dir, "plan", "migrate", "--json"}, &out); err == nil {
		t.Fatal("plan opened a nonexistent SQLite database")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only plan created the database: %v", err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	body := invoke("plan", "migrate")
	var plan dbchange.ExecutionPlan
	if err := json.Unmarshal([]byte(body), &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.Bootstrap) != 1 || len(plan.Groups) != 1 || plan.Groups[0].Direction != "up" ||
		plan.Groups[0].FromVersion != 0 || plan.Groups[0].ToVersion != 2 ||
		!strings.Contains(body, "INSERT INTO _dbchange_migration_history") ||
		!strings.Contains(body, "ALTER TABLE invoices ADD COLUMN") {
		t.Fatalf("unexpected plan %s", body)
	}
	before, err := os.ReadFile(path)
	if err != nil || len(before) != 0 {
		t.Fatalf("planning changed the SQLite file (%d bytes): %v", len(before), err)
	}
	success := invoke("exec", "migrate")
	if !strings.Contains(success, `"ok": true`) {
		t.Fatalf("execution failed: %s", success)
	}
	table := invoke("status", "--table", "invoices")
	if !strings.Contains(table, `"table": "main.invoices"`) || !strings.Contains(table, `"checkpoint": 2`) {
		t.Fatalf("unexpected table status %s", table)
	}
	rollback := invoke("plan", "down", "--to", "1")
	if !strings.Contains(rollback, "DELETE FROM _dbchange_migration_history") || !strings.Contains(rollback, "DROP COLUMN status") {
		t.Fatalf("incomplete rollback plan: %s", rollback)
	}
	invoke("exec", "down", "--to", "1")
	if status := invoke("status"); !strings.Contains(status, `"checkpoint": 1`) {
		t.Fatalf("rollback did not advance to requested checkpoint: %s", status)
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
	err := run(ctx, []string{"--dir", filepath.Dir(dir), "exec", "down", "--steps", "1"}, &output)
	if !errors.As(err, &usage) || !strings.Contains(err.Error(), "single group directory") {
		t.Fatalf("accepted a root directory for rollback: %v", err)
	}
}
