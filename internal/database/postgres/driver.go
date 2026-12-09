package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/0cloud-ai/database-change/internal/database"
	"github.com/0cloud-ai/database-change/internal/model"
	_ "github.com/jackc/pgx/v5/stdlib"
)

type Driver struct{}

var _ database.Driver = Driver{}

func (Driver) Open(dsn string) (*sql.DB, error) {
	if !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://") {
		return nil, errors.New("PostgreSQL requires a postgres:// DATABASE_URL")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, errors.New("open postgres database: invalid connection configuration")
	}
	return db, nil
}

// Bind converts placeholders in dbchange's metadata SQL. User SQL is executed as written.
func (Driver) Bind(query string) string {
	var out strings.Builder
	n := 0
	for _, c := range query {
		if c == '?' {
			n++
			out.WriteString("$" + strconv.Itoa(n))
		} else {
			out.WriteRune(c)
		}
	}
	return out.String()
}

func (Driver) Mode() database.Mode { return database.AtomicVersion }

func (Driver) Metadata() database.Metadata {
	return database.Metadata{Schema: "dbchange", TextType: "TEXT", ClaimConflict: " ON CONFLICT DO NOTHING"}
}

func (Driver) Prepare(context.Context, *sql.Conn) (func(), error) { return nil, nil }

func (Driver) Lock(ctx context.Context, conn *sql.Conn, key string, wait time.Duration) (func(), error) {
	sum := sha256.Sum256([]byte("dbchange:" + key))
	id := int64(binary.BigEndian.Uint64(sum[:8]))
	return database.AdvisoryLock(ctx, conn, wait, "SELECT pg_try_advisory_lock($1)", "SELECT pg_advisory_unlock($1)", id)
}

func (Driver) Write(ctx context.Context, conn *sql.Conn, work func(database.Queryer) error) error {
	return database.Transaction(ctx, conn, func(tx database.Queryer) error {
		if _, err := tx.ExecContext(ctx, "SET LOCAL search_path = public, pg_catalog"); err != nil {
			return err
		}
		return work(tx)
	})
}

func (Driver) Exists(ctx context.Context, q database.Queryer, n model.Name) (bool, error) {
	const query = "SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=$1 AND c.relname=$2 AND c.relkind='r')"
	var exists bool
	err := q.QueryRowContext(ctx, query, n.Schema, n.Table).Scan(&exists)
	return exists, err
}

func (Driver) LockTables(ctx context.Context, tx database.Queryer, names []model.Name) error {
	for _, n := range names {
		if _, err := tx.ExecContext(ctx, "LOCK TABLE "+model.Postgres.Qualified(n)+" IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
	}
	return nil
}

func (Driver) SeedTable(ctx context.Context, tx database.Queryer, name model.Name) (database.SeedTable, error) {
	target := model.Postgres.Qualified(name)
	var info database.SeedTable
	const unsafe = "SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_trigger WHERE tgrelid=$1::regclass AND NOT tgisinternal AND tgenabled<>'D') OR EXISTS (SELECT 1 FROM pg_catalog.pg_rewrite WHERE ev_class=$1::regclass) OR EXISTS (SELECT 1 FROM pg_catalog.pg_constraint WHERE confrelid=$1::regclass AND contype='f' AND confdeltype IN ('c','n','d'))"
	if err := tx.QueryRowContext(ctx, unsafe, target).Scan(&info.Unsafe); err != nil || info.Unsafe {
		return info, err
	}
	var err error
	info.Columns, err = database.TextRows(ctx, tx, "SELECT CASE WHEN attgenerated='' AND attidentity='' THEN attname::text ELSE '' END FROM pg_catalog.pg_attribute WHERE attrelid=$1::regclass AND attnum>0 AND NOT attisdropped", target)
	if err != nil {
		return info, err
	}
	info.Primary, err = database.TextRows(ctx, tx, "SELECT a.attname FROM pg_catalog.pg_index i CROSS JOIN LATERAL unnest(i.indkey) WITH ORDINALITY AS k(attnum,ord) JOIN pg_catalog.pg_attribute a ON a.attrelid=i.indrelid AND a.attnum=k.attnum WHERE i.indrelid=$1::regclass AND i.indisprimary ORDER BY k.ord", target)
	return info, err
}
