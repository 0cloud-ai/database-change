package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/0cloud-ai/database-change/internal/model"
	"github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

type DB struct {
	SQL     *sql.DB
	Dialect model.Dialect
}

func Open(d model.Dialect, dsn string) (*sql.DB, error) {
	if dsn == "" {
		return nil, errors.New("DATABASE_URL is required")
	}
	driver := string(d)
	switch d {
	case model.Postgres:
		if !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://") {
			return nil, errors.New("PostgreSQL requires a postgres:// DATABASE_URL")
		}
		driver = "pgx"
	case model.MySQL:
		var conf *mysql.Config
		if strings.HasPrefix(dsn, "mysql://") {
			u, err := url.Parse(dsn)
			if err != nil || u.Hostname() == "" || u.User == nil || u.Fragment != "" {
				return nil, errors.New("invalid MySQL URL")
			}
			conf = mysql.NewConfig()
			conf.User = u.User.Username()
			conf.Passwd, _ = u.User.Password()
			conf.Net = "tcp"
			port := u.Port()
			if port == "" {
				port = "3306"
			}
			conf.Addr = net.JoinHostPort(u.Hostname(), port)
			conf.DBName = strings.TrimPrefix(u.Path, "/")
			params := u.Query()
			for key, values := range params {
				if key != "tls" || len(values) != 1 || values[0] != "true" {
					return nil, errors.New("unsupported MySQL URL option; only tls=true is accepted")
				}
				conf.TLSConfig = values[0]
			}
		} else {
			var err error
			conf, err = mysql.ParseDSN(dsn)
			if err != nil {
				return nil, errors.New("invalid MySQL DATABASE_URL")
			}
		}
		if conf.DBName == "" || conf.MultiStatements || conf.AllowAllFiles || conf.AllowCleartextPasswords {
			return nil, errors.New("MySQL requires a database and normal single-statement execution")
		}
		if conf.Params["foreign_key_checks"] == "0" {
			return nil, errors.New("MySQL requires foreign key checks")
		}
		conf.ParseTime = true
		dsn = conf.FormatDSN()
	case model.SQLite:
		if strings.HasPrefix(dsn, "sqlite://") {
			u, err := url.Parse(dsn)
			if err != nil || u.Host != "" || u.Path == "" || u.Fragment != "" {
				return nil, errors.New("use sqlite:///absolute/path or a SQLite file path")
			}
			u.Scheme = "file"
			dsn = u.String()
		}
		if strings.Contains(dsn, "://") && !strings.HasPrefix(dsn, "file://") {
			return nil, errors.New("SQLite requires a file path or SQLite URI")
		}
	default:
		return nil, errors.New("unsupported database dialect")
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s database: invalid connection configuration", d)
	}
	if d == model.SQLite {
		db.SetMaxOpenConns(1)
	}
	return db, nil
}

type Queryer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type session struct {
	conn *sql.Conn
	db   DB
}

func (db DB) bind(query string) string {
	if db.Dialect != model.Postgres {
		return query
	}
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

func (db DB) names() (groups, owners, history, journal string) {
	if db.Dialect == model.Postgres {
		return "dbchange.groups", "dbchange.table_owners", "dbchange.migration_history", "dbchange.journal"
	}
	return "_dbchange_groups", "_dbchange_table_owners", "_dbchange_migration_history", "_dbchange_journal"
}

func (db DB) exec(ctx context.Context, q Queryer, statement string, args ...any) (sql.Result, error) {
	return q.ExecContext(ctx, db.bind(statement), args...)
}

func (db DB) rows(ctx context.Context, q Queryer, statement string, args ...any) (*sql.Rows, error) {
	return q.QueryContext(ctx, db.bind(statement), args...)
}

func (db DB) row(ctx context.Context, q Queryer, statement string, args ...any) *sql.Row {
	return q.QueryRowContext(ctx, db.bind(statement), args...)
}

func discard(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}

func (s session) acquire(ctx context.Context, key string, wait time.Duration) (func(), error) {
	if s.db.Dialect == model.SQLite {
		return func() {}, nil
	}
	sum := sha256.Sum256([]byte("dbchange:" + key))
	id := int64(binary.BigEndian.Uint64(sum[:8]))
	name := "dbchange:" + hex.EncodeToString(sum[:27])
	if s.db.Dialect == model.MySQL {
		var database string
		if err := s.conn.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&database); err != nil {
			return nil, err
		}
		sum = sha256.Sum256([]byte("dbchange:" + database + ":" + key))
		name = "dbchange:" + hex.EncodeToString(sum[:27])
	}
	waitCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		var ok bool
		var err error
		if s.db.Dialect == model.Postgres {
			err = s.conn.QueryRowContext(waitCtx, "SELECT pg_try_advisory_lock($1)", id).Scan(&ok)
		} else {
			err = s.conn.QueryRowContext(waitCtx, "SELECT GET_LOCK(?, 0)", name).Scan(&ok)
		}
		if err != nil {
			discard(s.conn)
			return nil, fmt.Errorf("acquire group lock: %w", err)
		}
		if ok {
			break
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-waitCtx.Done():
			timer.Stop()
			return nil, fmt.Errorf("group lock: %w", waitCtx.Err())
		case <-timer.C:
		}
	}
	return func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		var ok bool
		var err error
		if s.db.Dialect == model.Postgres {
			err = s.conn.QueryRowContext(cleanup, "SELECT pg_advisory_unlock($1)", id).Scan(&ok)
		} else {
			err = s.conn.QueryRowContext(cleanup, "SELECT RELEASE_LOCK(?)", name).Scan(&ok)
		}
		if err != nil || !ok {
			discard(s.conn)
		}
	}, nil
}

func (s session) configureSQLite() (func(), error) {
	var foreign, busy int
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreign); err != nil {
		return nil, err
	}
	if err := s.conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busy); err != nil {
		return nil, err
	}
	restore := func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_, first := s.conn.ExecContext(cleanup, fmt.Sprintf("PRAGMA foreign_keys=%d", foreign))
		_, second := s.conn.ExecContext(cleanup, fmt.Sprintf("PRAGMA busy_timeout=%d", busy))
		if first != nil || second != nil {
			discard(s.conn)
		}
	}
	if _, err := s.conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); err != nil {
		return nil, err
	}
	if _, err := s.conn.ExecContext(ctx, "PRAGMA busy_timeout=30000"); err != nil {
		restore()
		return nil, err
	}
	return restore, nil
}

func (s session) tx(ctx context.Context, work func(Queryer) error) error {
	if s.db.Dialect == model.SQLite {
		if _, err := s.conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
			return err
		}
		committed := false
		defer func() {
			if committed {
				return
			}
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := s.conn.ExecContext(cleanup, "ROLLBACK"); err != nil {
				discard(s.conn)
			}
		}()
		if err := work(s.conn); err != nil {
			return err
		}
		if _, err := s.conn.ExecContext(ctx, "COMMIT"); err != nil {
			return fmt.Errorf("commit outcome unknown; inspect status: %w", err)
		}
		committed = true
		return nil
	}
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if s.db.Dialect == model.Postgres {
		if _, err := tx.ExecContext(ctx, "SET LOCAL search_path = public, pg_catalog"); err != nil {
			return err
		}
	}
	if err := work(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit outcome unknown; inspect status: %w", err)
	}
	return nil
}

func (db DB) Read(ctx context.Context, work func(Queryer) error) error {
	if db.SQL == nil {
		return errors.New("this command requires a database connection")
	}
	opts := &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}
	if db.Dialect == model.SQLite {
		opts = &sql.TxOptions{ReadOnly: true}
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

func (db DB) WithWrite(ctx context.Context, id string, wait time.Duration, work func(session) error) error {
	if db.SQL == nil {
		return errors.New("this command requires a database connection")
	}
	conn, err := db.SQL.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	s := session{conn, db}
	if db.Dialect == model.SQLite {
		restore, err := s.configureSQLite()
		if err != nil {
			return err
		}
		defer restore()
	} else if db.Dialect == model.MySQL {
		var foreign bool
		var mode string
		if err := conn.QueryRowContext(ctx, "SELECT @@foreign_key_checks,@@sql_mode").Scan(&foreign, &mode); err != nil {
			return err
		}
		if !foreign {
			return errors.New("MySQL foreign_key_checks must be enabled")
		}
		if !strings.Contains(mode, "STRICT_TRANS_TABLES") && !strings.Contains(mode, "STRICT_ALL_TABLES") {
			return errors.New("MySQL requires a strict SQL mode")
		}
	}
	// Bootstrap is independent of group locks: no operation holds both at once.
	release, err := s.acquire(ctx, "metadata", wait)
	if err != nil {
		return err
	}
	if db.Dialect == model.MySQL {
		err = db.bootstrap(ctx, conn)
	} else {
		err = s.tx(ctx, func(tx Queryer) error { return db.bootstrap(ctx, tx) })
	}
	release()
	if err != nil {
		return fmt.Errorf("initialize migration history: %w", err)
	}
	unlock, err := s.acquire(ctx, "group:"+id, wait)
	if err != nil {
		return err
	}
	defer unlock()
	return work(s)
}

func (db DB) bootstrap(ctx context.Context, q Queryer) error {
	g, o, h, j := db.names()
	ready := true
	tables := []string{g, o, h}
	if db.Dialect == model.MySQL {
		tables = append(tables, j)
	}
	for _, table := range tables {
		n := model.Name{Table: table}
		if db.Dialect == model.Postgres {
			n.Schema, n.Table, _ = strings.Cut(table, ".")
		}
		exists, err := db.exists(ctx, q, n)
		if err != nil {
			return err
		}
		ready = ready && exists
	}
	if ready {
		return nil
	}
	if db.Dialect == model.Postgres {
		if _, err := q.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS dbchange"); err != nil {
			return err
		}
	}
	textType := "TEXT"
	options := ""
	if db.Dialect == model.MySQL {
		options = " ENGINE=InnoDB"
		textType = "LONGTEXT"
	}
	statements := []string{
		"CREATE TABLE IF NOT EXISTS " + g + " (group_id VARCHAR(63) PRIMARY KEY, baseline BIGINT NOT NULL DEFAULT 0)",
		"CREATE TABLE IF NOT EXISTS " + o + " (schema_name VARCHAR(63) NOT NULL, table_name VARCHAR(63) NOT NULL, group_id VARCHAR(63) NOT NULL, PRIMARY KEY(schema_name, table_name))",
		"CREATE TABLE IF NOT EXISTS " + h + " (group_id VARCHAR(63) NOT NULL, version BIGINT NOT NULL, name VARCHAR(255) NOT NULL, up_sha CHAR(64) NOT NULL, down_sha CHAR(64) NOT NULL, applied_at VARCHAR(40) NOT NULL, up_sql " + textType + " NOT NULL, down_sql " + textType + " NOT NULL, PRIMARY KEY(group_id, version))",
	}
	if db.Dialect == model.MySQL {
		statements = append(statements, "CREATE TABLE IF NOT EXISTS "+j+" (group_id VARCHAR(63) PRIMARY KEY, version BIGINT NOT NULL, direction VARCHAR(4) NOT NULL, up_sha CHAR(64) NOT NULL, down_sha CHAR(64) NOT NULL)")
	}
	for _, stmt := range statements {
		if _, err := q.ExecContext(ctx, stmt+options); err != nil {
			return err
		}
	}
	return nil
}
