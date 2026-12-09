package sqlite

import (
	"context"
	"errors"
	"testing"

	"github.com/0cloud-ai/database-change/internal/database"
	"github.com/0cloud-ai/database-change/internal/model"
)

func TestNormalizeDSN(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"billing.sqlite", "billing.sqlite"},
		{"sqlite:///tmp/billing%20db.sqlite", "file:///tmp/billing%20db.sqlite"},
		{"file:billing.sqlite?mode=rwc", "file:billing.sqlite?mode=rwc"},
	} {
		got, err := normalizeDSN(test.input)
		if err != nil || got != test.want {
			t.Fatalf("normalizeDSN(%q) = %q, %v", test.input, got, err)
		}
	}
	if _, err := normalizeDSN("sqlite://host/tmp/billing.sqlite"); err == nil {
		t.Fatal("accepted nonlocal SQLite URL")
	}
}

func TestWriteRollsBackAndRestoresConnectionSettings(t *testing.T) {
	ctx := context.Background()
	d := Driver{}
	db, err := d.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
		t.Fatal(err)
	}
	restore, err := d.Prepare(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("abort migration")
	err = d.Write(ctx, conn, func(tx database.Queryer) error {
		if _, err := tx.ExecContext(ctx, "CREATE TABLE scratch(id integer)"); err != nil {
			return err
		}
		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatalf("write returned %v", err)
	}
	exists, err := d.Exists(ctx, conn, model.Name{Table: "scratch"})
	if err != nil || exists {
		t.Fatalf("failed write left its table: %v, %v", exists, err)
	}
	restore()
	var foreign int
	if err = conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreign); err != nil || foreign != 0 {
		t.Fatalf("foreign_keys = %d, %v", foreign, err)
	}
}
