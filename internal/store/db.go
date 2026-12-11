package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/0cloud-ai/database-change/internal/database"
	"github.com/0cloud-ai/database-change/internal/database/mysql"
	"github.com/0cloud-ai/database-change/internal/database/postgres"
	"github.com/0cloud-ai/database-change/internal/database/sqlite"
	"github.com/0cloud-ai/database-change/internal/model"
)

var drivers = map[model.Dialect]database.Driver{
	model.Postgres: postgres.Driver{},
	model.MySQL:    mysql.Driver{},
	model.SQLite:   sqlite.Driver{},
}

type DB struct {
	SQL     *sql.DB
	Dialect model.Dialect
	driver  database.Driver
}

func New(pool *sql.DB, dialect model.Dialect) DB {
	return DB{SQL: pool, Dialect: dialect, driver: drivers[dialect]}
}

func Open(dialect model.Dialect, dsn string) (*sql.DB, error) {
	if dsn == "" {
		return nil, errors.New("DATABASE_URL is required")
	}
	driver := drivers[dialect]
	if driver == nil {
		return nil, fmt.Errorf("unsupported database dialect %q", dialect)
	}
	return driver.Open(dsn)
}

func OpenReadOnly(dialect model.Dialect, dsn string) (*sql.DB, error) {
	if dsn == "" || dialect != model.SQLite {
		return Open(dialect, dsn)
	}
	return (sqlite.Driver{}).OpenReadOnly(dsn)
}

type Queryer = database.Queryer

type session struct {
	conn   *sql.Conn
	driver database.Driver
}

func (s session) tx(ctx context.Context, work func(Queryer) error) error {
	return s.driver.Write(ctx, s.conn, work)
}

func (db DB) names() (groups, owners, history, journal string) {
	meta := db.driver.Metadata()
	return meta.Name("groups").String(), meta.Name("table_owners").String(), meta.Name("migration_history").String(), meta.Name("journal").String()
}

func (db DB) rows(ctx context.Context, q Queryer, statement string, args ...any) (*sql.Rows, error) {
	return q.QueryContext(ctx, db.driver.Bind(statement), args...)
}

func (db DB) row(ctx context.Context, q Queryer, statement string, args ...any) *sql.Row {
	return q.QueryRowContext(ctx, db.driver.Bind(statement), args...)
}

func (db DB) Read(ctx context.Context, work func(Queryer) error) error {
	if db.SQL == nil {
		return errors.New("this command requires a database connection")
	}
	opts := &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}
	if db.driver.Mode() == database.AtomicBatch {
		opts.Isolation = sql.LevelDefault
	}
	tx, err := db.SQL.BeginTx(ctx, opts)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := work(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (db DB) withWrite(ctx context.Context, id string, wait time.Duration, work func(session) error) error {
	if db.SQL == nil {
		return errors.New("this command requires a database connection")
	}
	conn, err := db.SQL.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	s := session{conn, db.driver}
	cleanup, err := db.driver.Prepare(ctx, conn)
	if err != nil {
		return err
	}
	if cleanup != nil {
		defer cleanup()
	}

	// Bootstrap and group execution never hold both locks at once.
	release, err := db.driver.Lock(ctx, conn, "metadata", wait)
	if err != nil {
		return err
	}
	if db.driver.Mode() == database.JournaledDDL {
		err = db.bootstrap(ctx, conn)
	} else {
		err = s.tx(ctx, func(tx Queryer) error { return db.bootstrap(ctx, tx) })
	}
	if release != nil {
		release()
	}
	if err != nil {
		return fmt.Errorf("initialize migration history: %w", err)
	}

	unlock, err := db.driver.Lock(ctx, conn, "group:"+id, wait)
	if err != nil {
		return err
	}
	if unlock != nil {
		defer unlock()
	}
	return work(s)
}

func (db DB) bootstrap(ctx context.Context, q Queryer) error {
	ops, err := db.BootstrapOperations(ctx, q)
	if err != nil {
		return err
	}
	return db.applyOperations(ctx, q, ops, "")
}

func (db DB) BootstrapOperations(ctx context.Context, q Queryer) ([]Operation, error) {
	meta := db.driver.Metadata()
	tables := []string{"groups", "table_owners", "migration_history"}
	journaled := db.driver.Mode() == database.JournaledDDL
	if journaled {
		tables = append(tables, "journal")
	}
	ready := true
	for _, table := range tables {
		exists, err := db.driver.Exists(ctx, q, meta.Name(table))
		if err != nil {
			return nil, err
		}
		ready = ready && exists
	}
	if ready {
		return []Operation{}, nil
	}
	ops := []Operation{}
	if meta.Schema != "" {
		ops = append(ops, db.metadataSQL("CREATE SCHEMA IF NOT EXISTS "+meta.Schema))
	}
	g, o, h, j := db.names()
	statements := []string{
		"CREATE TABLE IF NOT EXISTS " + g + " (group_id VARCHAR(63) PRIMARY KEY, baseline BIGINT NOT NULL DEFAULT 0)",
		"CREATE TABLE IF NOT EXISTS " + o + " (schema_name VARCHAR(63) NOT NULL, table_name VARCHAR(63) NOT NULL, group_id VARCHAR(63) NOT NULL, PRIMARY KEY(schema_name, table_name))",
		"CREATE TABLE IF NOT EXISTS " + h + " (group_id VARCHAR(63) NOT NULL, version BIGINT NOT NULL, name VARCHAR(255) NOT NULL, up_sha CHAR(64) NOT NULL, down_sha CHAR(64) NOT NULL, applied_at VARCHAR(40) NOT NULL, up_sql " + meta.TextType + " NOT NULL, down_sql " + meta.TextType + " NOT NULL, PRIMARY KEY(group_id, version))",
	}
	if journaled {
		statements = append(statements, "CREATE TABLE IF NOT EXISTS "+j+" (group_id VARCHAR(63) PRIMARY KEY, version BIGINT NOT NULL, direction VARCHAR(4) NOT NULL, up_sha CHAR(64) NOT NULL, down_sha CHAR(64) NOT NULL)")
	}
	for _, stmt := range statements {
		ops = append(ops, db.metadataSQL(stmt+meta.TableSuffix))
	}
	return ops, nil
}
