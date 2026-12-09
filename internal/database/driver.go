// Package database defines the engine-specific part of running migrations.
package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"time"

	"github.com/0cloud-ai/database-change/internal/model"
)

type Queryer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type Mode uint8

const (
	AtomicVersion Mode = iota
	AtomicBatch
	JournaledDDL
)

type Metadata struct {
	Schema        string
	Prefix        string
	TextType      string
	TableSuffix   string
	ClaimConflict string
}

func (m Metadata) Name(table string) model.Name {
	return model.Name{Schema: m.Schema, Table: m.Prefix + table}
}

type SeedTable struct {
	Columns []string
	Primary []string
	Unsafe  bool
}

// Driver owns SQL that depends on one engine. The store owns version ordering,
// history, table ownership, and recovery decisions.
type Driver interface {
	Open(dsn string) (*sql.DB, error)
	Bind(query string) string
	Mode() Mode
	Metadata() Metadata
	Prepare(context.Context, *sql.Conn) (cleanup func(), err error)
	Lock(context.Context, *sql.Conn, string, time.Duration) (unlock func(), err error)
	Write(context.Context, *sql.Conn, func(Queryer) error) error
	Exists(context.Context, Queryer, model.Name) (bool, error)
	Definition(context.Context, Queryer, model.Name) (string, error)
	LockTables(context.Context, Queryer, []model.Name) error
	SeedTable(context.Context, Queryer, model.Name) (SeedTable, error)
}

// StatementGuard is implemented by engines that need a live dependency check
// even for statements that passed the offline model.
type StatementGuard interface {
	CheckStatement(context.Context, Queryer, model.Statement) error
}

func TextRows(ctx context.Context, q Queryer, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var values []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

// Discard prevents database/sql from reusing a connection with unknown
// transaction state, session settings, or advisory locks.
func Discard(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}

func AdvisoryLock(ctx context.Context, conn *sql.Conn, wait time.Duration, acquire, release string, key any) (func(), error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	poll := time.NewTicker(50 * time.Millisecond)
	defer poll.Stop()

	for {
		var locked bool
		if err := conn.QueryRowContext(ctx, acquire, key).Scan(&locked); err != nil {
			Discard(conn)
			return nil, fmt.Errorf("acquire group lock: %w", err)
		}
		if locked {
			break
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("group lock: %w", ctx.Err())
		case <-poll.C:
		}
	}

	return func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var unlocked bool
		if err := conn.QueryRowContext(cleanup, release, key).Scan(&unlocked); err != nil || !unlocked {
			Discard(conn)
		}
	}, nil
}

// Transaction runs one version or one metadata operation.
func Transaction(ctx context.Context, conn *sql.Conn, work func(Queryer) error) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := work(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit outcome unknown; inspect status: %w", err)
	}
	return nil
}
