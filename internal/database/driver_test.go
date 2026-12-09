package database_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/0cloud-ai/database-change/internal/database"
	_ "modernc.org/sqlite"
)

func connection(t *testing.T) *sql.Conn {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestTransactionCommitsOnlySuccessfulWork(t *testing.T) {
	ctx := context.Background()
	conn := connection(t)
	if _, err := conn.ExecContext(ctx, "CREATE TABLE history(version integer)"); err != nil {
		t.Fatal(err)
	}
	stopped := errors.New("work failed")
	for _, test := range []struct {
		returned error
		count    int
	}{
		{stopped, 0},
		{nil, 1},
	} {
		err := database.Transaction(ctx, conn, func(tx database.Queryer) error {
			if _, err := tx.ExecContext(ctx, "INSERT INTO history VALUES(1)"); err != nil {
				return err
			}
			return test.returned
		})
		if !errors.Is(err, test.returned) {
			t.Fatalf("Transaction returned %v, want %v", err, test.returned)
		}
		var count int
		if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM history").Scan(&count); err != nil || count != test.count {
			t.Fatalf("history count = %d, %v, want %d", count, err, test.count)
		}
	}
}

func TestAdvisoryLockWaitIsBounded(t *testing.T) {
	conn := connection(t)
	_, err := database.AdvisoryLock(context.Background(), conn, 20*time.Millisecond, "SELECT ?=1", "SELECT ?=1", 0)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting for an unavailable lock returned %v", err)
	}

	release, err := database.AdvisoryLock(context.Background(), conn, time.Second, "SELECT ?=1", "SELECT ?=1", 1)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if err := conn.PingContext(context.Background()); err != nil {
		t.Fatalf("successful unlock discarded the connection: %v", err)
	}
}
