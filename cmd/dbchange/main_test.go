package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
