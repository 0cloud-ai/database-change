package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/0cloud-ai/database-change/internal/database"
	"github.com/0cloud-ai/database-change/internal/model"
	_ "modernc.org/sqlite"
)

type Driver struct{}

var _ database.Driver = Driver{}
var _ database.StatementGuard = Driver{}

func (Driver) Open(dsn string) (*sql.DB, error) {
	normalized, err := normalizeDSN(dsn)
	if err != nil {
		return nil, err
	}
	return open(normalized)
}

func (Driver) OpenReadOnly(dsn string) (*sql.DB, error) {
	normalized, err := normalizeDSN(dsn)
	if err != nil {
		return nil, err
	}
	if normalized == ":memory:" {
		return open(normalized)
	}
	var uri *url.URL
	if strings.HasPrefix(normalized, "file:") {
		uri, err = url.Parse(normalized)
	} else {
		var path string
		path, err = filepath.Abs(normalized)
		uri = &url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	}
	if err != nil {
		return nil, errors.New("invalid SQLite database path")
	}
	params := uri.Query()
	if params.Get("mode") != "memory" && uri.Opaque != ":memory:" {
		params.Set("mode", "ro")
	}
	uri.RawQuery = params.Encode()
	return open(uri.String())
}

func open(dsn string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, errors.New("open sqlite database: invalid connection configuration")
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func normalizeDSN(dsn string) (string, error) {
	if strings.HasPrefix(dsn, "sqlite://") {
		u, err := url.Parse(dsn)
		if err != nil || u.Host != "" || u.Path == "" || u.Fragment != "" {
			return "", errors.New("use sqlite:///absolute/path or a SQLite file path")
		}
		u.Scheme = "file"
		return u.String(), nil
	}
	if strings.Contains(dsn, "://") && !strings.HasPrefix(dsn, "file://") {
		return "", errors.New("SQLite requires a file path or SQLite URI")
	}
	return dsn, nil
}

func (Driver) Bind(query string) string { return query }

func (Driver) Mode() database.Mode { return database.AtomicBatch }

func (Driver) Metadata() database.Metadata {
	return database.Metadata{Prefix: "_dbchange_", TextType: "TEXT", ClaimConflict: " ON CONFLICT DO NOTHING"}
}

// BEGIN IMMEDIATE provides SQLite's write lock.
func (Driver) Lock(context.Context, *sql.Conn, string, time.Duration) (func(), error) {
	return nil, nil
}

func (Driver) Prepare(ctx context.Context, conn *sql.Conn) (func(), error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var foreign, busy int
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreign); err != nil {
		return nil, err
	}
	if err := conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busy); err != nil {
		return nil, err
	}

	restore := func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, foreignErr := conn.ExecContext(cleanup, fmt.Sprintf("PRAGMA foreign_keys=%d", foreign))
		_, busyErr := conn.ExecContext(cleanup, fmt.Sprintf("PRAGMA busy_timeout=%d", busy))
		if foreignErr != nil || busyErr != nil {
			database.Discard(conn)
		}
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); err != nil {
		database.Discard(conn)
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA busy_timeout=30000"); err != nil {
		restore()
		return nil, err
	}
	return restore, nil
}

func (Driver) Write(ctx context.Context, conn *sql.Conn, work func(database.Queryer) error) error {
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(cleanup, "ROLLBACK"); err != nil {
			database.Discard(conn)
		}
	}()
	if err := work(conn); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("commit outcome unknown; inspect status: %w", err)
	}
	committed = true
	return nil
}

func (Driver) Exists(ctx context.Context, q database.Queryer, n model.Name) (bool, error) {
	var exists bool
	err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM main.sqlite_schema WHERE type='table' AND name=?)", n.Table).Scan(&exists)
	return exists, err
}

func (Driver) Definition(ctx context.Context, q database.Queryer, n model.Name) (string, error) {
	var ddl string
	if err := q.QueryRowContext(ctx, "SELECT sql FROM main.sqlite_schema WHERE type='table' AND name=?", n.Table).Scan(&ddl); err != nil {
		return "", err
	}
	indexes, err := database.TextRows(ctx, q, "SELECT sql FROM main.sqlite_schema WHERE type='index' AND tbl_name=? AND sql IS NOT NULL ORDER BY name", n.Table)
	return ddl + ";\n" + strings.Join(indexes, ";\n"), err
}

func (Driver) LockTables(context.Context, database.Queryer, []model.Name) error { return nil }

func (Driver) SeedTable(ctx context.Context, tx database.Queryer, name model.Name) (database.SeedTable, error) {
	var info database.SeedTable
	const unsafe = "SELECT EXISTS(SELECT 1 FROM main.sqlite_schema WHERE type='trigger' AND tbl_name=?) OR EXISTS(SELECT 1 FROM main.sqlite_schema t, pragma_foreign_key_list(t.name) f WHERE t.type='table' AND f.[table]=? AND f.on_delete IN ('CASCADE','SET NULL','SET DEFAULT'))"
	if err := tx.QueryRowContext(ctx, unsafe, name.Table, name.Table).Scan(&info.Unsafe); err != nil || info.Unsafe {
		return info, err
	}
	var err error
	info.Columns, err = database.TextRows(ctx, tx, "SELECT CASE WHEN hidden=0 THEN name ELSE '' END FROM pragma_table_xinfo(?)", name.Table)
	if err != nil {
		return info, err
	}
	info.Primary, err = database.TextRows(ctx, tx, "SELECT name FROM pragma_table_info(?) WHERE pk>0 ORDER BY pk", name.Table)
	return info, err
}

func (Driver) CheckStatement(ctx context.Context, q database.Queryer, stmt model.Statement) error {
	for _, name := range stmt.DroppedTables(model.SQLite) {
		const query = "SELECT EXISTS(SELECT 1 FROM main.sqlite_schema t, pragma_foreign_key_list(t.name) f WHERE t.type='table' AND t.name<>? AND f.[table]=? AND f.on_delete IN ('CASCADE','SET NULL','SET DEFAULT'))"
		var unsafe bool
		if err := q.QueryRowContext(ctx, query, name.Table, name.Table).Scan(&unsafe); err != nil {
			return err
		}
		if unsafe {
			return fmt.Errorf("dropping %s would affect data in another table", name)
		}
	}
	return nil
}
