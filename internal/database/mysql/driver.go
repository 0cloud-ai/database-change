package mysql

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/0cloud-ai/database-change/internal/database"
	"github.com/0cloud-ai/database-change/internal/model"
	"github.com/go-sql-driver/mysql"
)

type Driver struct{}

var _ database.Driver = Driver{}

func (Driver) Open(dsn string) (*sql.DB, error) {
	conf, err := parseDSN(dsn)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("mysql", conf.FormatDSN())
	if err != nil {
		return nil, errors.New("open mysql database: invalid connection configuration")
	}
	return db, nil
}

func parseDSN(dsn string) (*mysql.Config, error) {
	var conf *mysql.Config
	if strings.HasPrefix(dsn, "mysql://") {
		var err error
		conf, err = parseURL(dsn)
		if err != nil {
			return nil, err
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
	return conf, nil
}

func parseURL(dsn string) (*mysql.Config, error) {
	u, err := url.Parse(dsn)
	if err != nil || u.Hostname() == "" || u.User == nil || u.Fragment != "" {
		return nil, errors.New("invalid MySQL URL")
	}
	conf := mysql.NewConfig()
	conf.User = u.User.Username()
	conf.Passwd, _ = u.User.Password()
	conf.Net = "tcp"
	port := u.Port()
	if port == "" {
		port = "3306"
	}
	conf.Addr = net.JoinHostPort(u.Hostname(), port)
	conf.DBName = strings.TrimPrefix(u.Path, "/")
	params, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, errors.New("invalid MySQL URL option")
	}
	for key, values := range params {
		if key != "tls" || len(values) != 1 || values[0] != "true" {
			return nil, errors.New("unsupported MySQL URL option; only tls=true is accepted")
		}
		conf.TLSConfig = values[0]
	}
	return conf, nil
}

func (Driver) Bind(query string) string { return query }

func (Driver) Mode() database.Mode { return database.JournaledDDL }

func (Driver) Metadata() database.Metadata {
	return database.Metadata{
		Prefix: "_dbchange_", TextType: "LONGTEXT", TableSuffix: " ENGINE=InnoDB",
		ClaimConflict: " ON DUPLICATE KEY UPDATE group_id=group_id",
	}
}

func (Driver) Prepare(ctx context.Context, conn *sql.Conn) (func(), error) {
	var foreign bool
	var mode string
	if err := conn.QueryRowContext(ctx, "SELECT @@foreign_key_checks,@@sql_mode").Scan(&foreign, &mode); err != nil {
		return nil, err
	}
	if !foreign {
		return nil, errors.New("MySQL foreign_key_checks must be enabled")
	}
	if !strings.Contains(mode, "STRICT_TRANS_TABLES") && !strings.Contains(mode, "STRICT_ALL_TABLES") {
		return nil, errors.New("MySQL requires a strict SQL mode")
	}
	return nil, nil
}

func (Driver) Lock(ctx context.Context, conn *sql.Conn, key string, wait time.Duration) (func(), error) {
	var dbName string
	if err := conn.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&dbName); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte("dbchange:" + dbName + ":" + key))
	name := "dbchange:" + hex.EncodeToString(sum[:27])
	return database.AdvisoryLock(ctx, conn, wait, "SELECT GET_LOCK(?, 0)", "SELECT RELEASE_LOCK(?)", name)
}

func (Driver) Write(ctx context.Context, conn *sql.Conn, work func(database.Queryer) error) error {
	return database.Transaction(ctx, conn, work)
}

func (Driver) Exists(ctx context.Context, q database.Queryer, n model.Name) (bool, error) {
	const query = "SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name=? AND table_type='BASE TABLE')"
	var exists bool
	err := q.QueryRowContext(ctx, query, n.Table).Scan(&exists)
	return exists, err
}

func (Driver) Definition(ctx context.Context, q database.Queryer, n model.Name) (string, error) {
	var name, ddl string
	err := q.QueryRowContext(ctx, "SHOW CREATE TABLE "+model.MySQL.Qualified(n)).Scan(&name, &ddl)
	return ddl, err
}

func (Driver) LockTables(ctx context.Context, tx database.Queryer, names []model.Name) error {
	for _, n := range names {
		// The read takes a metadata lock until the encompassing transaction commits.
		rows, err := tx.QueryContext(ctx, "SELECT 1 FROM "+model.MySQL.Qualified(n)+" LIMIT 0")
		if err != nil {
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}

func (Driver) SeedTable(ctx context.Context, tx database.Queryer, name model.Name) (database.SeedTable, error) {
	var info database.SeedTable
	const unsafe = "SELECT EXISTS(SELECT 1 FROM information_schema.triggers WHERE event_object_schema=DATABASE() AND event_object_table=?) OR EXISTS(SELECT 1 FROM information_schema.referential_constraints WHERE unique_constraint_schema=DATABASE() AND referenced_table_name=? AND delete_rule IN ('CASCADE','SET NULL','SET DEFAULT')) OR NOT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name=? AND engine='InnoDB')"
	if err := tx.QueryRowContext(ctx, unsafe, name.Table, name.Table, name.Table).Scan(&info.Unsafe); err != nil || info.Unsafe {
		return info, err
	}
	var err error
	info.Columns, err = database.TextRows(ctx, tx, "SELECT CASE WHEN extra='' OR extra='DEFAULT_GENERATED' THEN column_name ELSE '' END FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name=?", name.Table)
	if err != nil {
		return info, err
	}
	info.Primary, err = database.TextRows(ctx, tx, "SELECT column_name FROM information_schema.key_column_usage WHERE table_schema=DATABASE() AND table_name=? AND constraint_name='PRIMARY' ORDER BY ordinal_position", name.Table)
	return info, err
}
