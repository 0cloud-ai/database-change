package dbchange

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func fixture(d Dialect, group, table string, full bool) fstest.MapFS {
	prefix := "migrations/" + group + "/"
	files := fstest.MapFS{}
	put := func(path, text string) { files[prefix+path] = &fstest.MapFile{Data: []byte(text)} }
	put("group.json", fmt.Sprintf("{\"dialect\":%q}", d))
	initial := fmt.Sprintf("CREATE TABLE %s (id integer PRIMARY KEY);", table)
	put("changes/0001_create.up.sql", initial)
	put("changes/0001_create.down.sql", "DROP TABLE "+table+";")
	if full {
		put("changes/0002_status.up.sql", "ALTER TABLE "+table+" ADD COLUMN status varchar(20) NOT NULL DEFAULT 'pending';")
		put("changes/0002_status.down.sql", "ALTER TABLE "+table+" DROP COLUMN status;")
		put("changes/0003_seed.up.sql", "INSERT INTO "+table+"(id,status) VALUES (1,'ready');")
		put("changes/0003_seed.down.sql", "DELETE FROM "+table+" WHERE id=1 AND status='ready';")
		put("ddl/"+table+".sql", "CREATE TABLE "+table+" (id integer PRIMARY KEY, status varchar(20) NOT NULL DEFAULT 'pending');")
	} else {
		put("ddl/"+table+".sql", initial)
	}
	return files
}

func TestValidateOffline(t *testing.T) {
	for _, dialect := range []Dialect{Postgres, MySQL, SQLite} {
		t.Run(string(dialect), func(t *testing.T) {
			files := fixture(dialect, "billing", "invoices", true)
			r, err := New(files, nil, Options{Dir: "migrations/billing"})
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Validate(context.Background()); err != nil {
				t.Fatal(err)
			}
			files["migrations/billing/changes/0003_seed.down.sql"].Data =
				[]byte("DELETE FROM invoices WHERE id=2 AND status='ready';")
			if err := r.Validate(context.Background()); err == nil || !strings.Contains(err.Error(), "non-inverse DML") {
				t.Fatalf("wrong inverse was accepted: %v", err)
			}
			files["migrations/billing/changes/0003_seed.down.sql"].Data =
				[]byte("DELETE FROM invoices WHERE id=1 AND status='ready';")
			files["migrations/billing/ddl/invoices.sql"].Data =
				[]byte("CREATE TABLE invoices(id integer PRIMARY KEY,status varchar(20) NOT NULL);")
			if err := r.Validate(context.Background()); err == nil || !strings.Contains(err.Error(), "changes and ddl disagree") {
				t.Fatalf("missing default was accepted: %v", err)
			}
		})
	}
}

func TestLifecycle(t *testing.T) {
	for _, dialect := range []Dialect{SQLite, Postgres, MySQL} {
		t.Run(string(dialect), func(t *testing.T) {
			var dsn string
			switch dialect {
			case SQLite:
				dsn = filepath.Join(t.TempDir(), "test.sqlite")
			case Postgres:
				dsn = os.Getenv("DBCHANGE_POSTGRES_TEST_URL")
			case MySQL:
				dsn = os.Getenv("DBCHANGE_MYSQL_TEST_URL")
			}
			if dsn == "" {
				t.Skip("integration database URL unset")
			}
			db, err := Open(dialect, dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			group := fmt.Sprintf("it_%x", time.Now().UnixNano())
			table := group + "_invoice"
			if dialect == Postgres {
				table = "public." + table
			}
			// The file name and table name can be schema-qualified in PostgreSQL.
			files := fixture(dialect, group, table, true)
			r, err := New(files, db, Options{Dir: "migrations/" + group})
			if err != nil {
				t.Fatal(err)
			}
			if err = r.Up(ctx, 0); err != nil {
				t.Fatal(err)
			}
			if err = r.Up(ctx, 0); err != nil {
				t.Fatal(err)
			}
			state, err := r.Status(ctx)
			if err != nil || state.Checkpoint != 3 || len(state.Applied) != 3 {
				t.Fatalf("unexpected migration history: %#v %v", state, err)
			}
			old, err := New(fixture(dialect, group, table, false), db, Options{Dir: "migrations/" + group})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = db.ExecContext(ctx, "UPDATE "+table+" SET status='changed' WHERE id=1"); err != nil {
				t.Fatal(err)
			}
			if err = old.DownTo(ctx, 1); err == nil {
				t.Fatal("rollback deleted an independently changed record")
			}
			state, err = r.Status(ctx)
			if err != nil || state.Checkpoint != 3 {
				t.Fatalf("failed rollback changed checkpoint: %#v %v", state, err)
			}
			if _, err = db.ExecContext(ctx, "UPDATE "+table+" SET status='ready' WHERE id=1"); err != nil {
				t.Fatal(err)
			}
			if err = old.DownTo(ctx, 1); err != nil {
				t.Fatal(err)
			}
			state, err = old.Status(ctx)
			if err != nil || state.Checkpoint != 1 || len(state.Applied) != 1 {
				t.Fatalf("unexpected rollback history: %#v %v", state, err)
			}
			change := files["migrations/"+group+"/changes/0001_create.up.sql"]
			change.Data = append(change.Data, []byte("\n-- Changed after release\n")...)
			if err = r.Up(ctx, 0); err == nil || !strings.Contains(err.Error(), "history differs") {
				t.Fatalf("edited history was accepted: %v", err)
			}
			if err = old.Down(ctx, 1); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGroupIsolation(t *testing.T) {
	ctx := context.Background()
	db, err := Open(SQLite, filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	first, err := New(fixture(SQLite, "accounts", "accounts", true), db, Options{Dir: "migrations/accounts"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := New(fixture(SQLite, "billing", "invoices", true), db, Options{Dir: "migrations/billing"})
	if err != nil {
		t.Fatal(err)
	}
	if err = first.Up(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err = second.Up(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err = second.Down(ctx, 1); err != nil {
		t.Fatal(err)
	}
	status, err := Statuses(ctx, first, second)
	if err != nil || status[0].Checkpoint != 3 || status[1].Checkpoint != 2 {
		t.Fatalf("checkpoint crossed a group boundary: %#v %v", status, err)
	}
	other, err := New(fixture(SQLite, "users", "accounts", false), db, Options{Dir: "migrations/users"})
	if err != nil {
		t.Fatal(err)
	}
	if err = other.Up(ctx, 0); err == nil || !strings.Contains(err.Error(), "belongs to migration group") {
		t.Fatalf("overlapping ownership was accepted: %v", err)
	}
}

func TestAdopt(t *testing.T) {
	ctx := context.Background()
	db, err := Open(SQLite, filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE old_users(id integer PRIMARY KEY); INSERT INTO old_users VALUES(42)"); err != nil {
		t.Fatal(err)
	}
	r, err := New(fixture(SQLite, "users", "old_users", false), db, Options{Dir: "migrations/users"})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Adopt(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if err = r.Adopt(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if err = r.Down(ctx, 1); err == nil {
		t.Fatal("rollback crossed a legacy baseline")
	}
	var id int
	if err = db.QueryRow("SELECT id FROM old_users").Scan(&id); err != nil || id != 42 {
		t.Fatalf("adopt changed existing data: %v %d", err, id)
	}
}

func TestMySQLRepair(t *testing.T) {
	dsn := os.Getenv("DBCHANGE_MYSQL_TEST_URL")
	if dsn == "" {
		t.Skip("MySQL integration database URL unset")
	}
	db, err := Open(MySQL, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	group := fmt.Sprintf("repair_%x", time.Now().UnixNano())
	table := group + "_invoice"
	files := fixture(MySQL, group, table, true)
	root := "migrations/" + group
	r, err := New(files, db, Options{Dir: root})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Up(ctx, 1); err != nil {
		t.Fatal(err)
	}
	journal := func() {
		t.Helper()
		up := sha256.Sum256(files[root+"/changes/0002_status.up.sql"].Data)
		down := sha256.Sum256(files[root+"/changes/0002_status.down.sql"].Data)
		if _, err := db.Exec("INSERT INTO _dbchange_journal (group_id,version,direction,up_sha,down_sha) VALUES (?,2,'up',?,?)", group, hex.EncodeToString(up[:]), hex.EncodeToString(down[:])); err != nil {
			t.Fatal(err)
		}
	}
	journal()
	if err = r.Up(ctx, 1); err == nil {
		t.Fatal("an interrupted group accepted another migration")
	}
	if err = r.Repair(ctx); err != nil {
		t.Fatalf("repair before the DDL: %v", err)
	}
	state, err := r.Status(ctx)
	if err != nil || state.Checkpoint != 1 || state.Journal != nil {
		t.Fatalf("unexpected history: %#v %v", state, err)
	}
	journal()
	if _, err = db.Exec(string(files[root+"/changes/0002_status.up.sql"].Data)); err != nil {
		t.Fatal(err)
	}
	if err = r.Repair(ctx); err != nil {
		t.Fatalf("repair after the DDL: %v", err)
	}
	state, err = r.Status(ctx)
	if err != nil || state.Checkpoint != 2 || state.Journal != nil {
		t.Fatalf("unexpected history: %#v %v", state, err)
	}
	if err = r.Down(ctx, 2); err != nil {
		t.Fatal(err)
	}
}

func TestDisableDMLRejectsArchivedRollback(t *testing.T) {
	ctx := context.Background()
	db, err := Open(SQLite, filepath.Join(t.TempDir(), "rollback.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const dir = "migrations/billing"
	current, err := New(fixture(SQLite, "billing", "invoices", true), db, Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err = current.Up(ctx, 0); err != nil {
		t.Fatal(err)
	}

	oldFiles := fixture(SQLite, "billing", "invoices", false)
	oldFiles[dir+"/group.json"].Data = []byte("{\"dialect\":\"sqlite\",\"disableDml\":true}")
	old, err := New(oldFiles, db, Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err = old.DownTo(ctx, 1); err == nil || !strings.Contains(err.Error(), "disableDml") {
		t.Fatalf("expected archived DML to be rejected, got %v", err)
	}
	state, err := current.Status(ctx)
	if err != nil || state.Checkpoint != 3 {
		t.Fatalf("archive rejection changed the database checkpoint: %+v, %v", state, err)
	}
}
