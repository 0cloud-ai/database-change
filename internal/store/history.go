package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/0cloud-ai/database-change/internal/database"
	"github.com/0cloud-ai/database-change/internal/source"
)

type History struct {
	Version   int64  `json:"version"`
	Name      string `json:"name"`
	UpSHA     string `json:"up_sha256"`
	DownSHA   string `json:"down_sha256"`
	AppliedAt string `json:"applied_at"`
	UpSQL     string `json:"-"`
	DownSQL   string `json:"-"`
}

type Journal struct {
	Version   int64  `json:"version"`
	Direction string `json:"direction"`
	UpSHA     string `json:"up_sha256"`
	DownSHA   string `json:"down_sha256"`
}

type State struct {
	Group    string    `json:"group"`
	Baseline int64     `json:"baseline"`
	Applied  []History `json:"applied"`
	Journal  *Journal  `json:"interrupted,omitempty"`
}

func (s State) Checkpoint() int64 {
	if len(s.Applied) == 0 {
		return 0
	}
	return s.Applied[len(s.Applied)-1].Version
}

func (db DB) State(ctx context.Context, q Queryer, id string) (State, error) {
	out := State{Group: id, Applied: []History{}}
	g, _, h, j := db.names()
	present, err := db.driver.Exists(ctx, q, db.driver.Metadata().Name("groups"))
	if err != nil || !present {
		return out, err
	}
	err = db.row(ctx, q, "SELECT baseline FROM "+g+" WHERE group_id=?", id).Scan(&out.Baseline)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	rows, err := db.rows(ctx, q, "SELECT version,name,up_sha,down_sha,applied_at,up_sql,down_sql FROM "+h+" WHERE group_id=? ORDER BY version", id)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var record History
		if err = rows.Scan(&record.Version, &record.Name, &record.UpSHA, &record.DownSHA, &record.AppliedAt, &record.UpSQL, &record.DownSQL); err != nil {
			rows.Close()
			return out, err
		}
		out.Applied = append(out.Applied, record)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	if db.driver.Mode() == database.JournaledDDL {
		var pending Journal
		err := db.row(ctx, q, "SELECT version,direction,up_sha,down_sha FROM "+j+" WHERE group_id=?", id).Scan(&pending.Version, &pending.Direction, &pending.UpSHA, &pending.DownSHA)
		if err == nil {
			out.Journal = &pending
		} else if !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
	}
	return out, nil
}

func checkHistory(state State, g *source.Group, allowNewer bool) error {
	for i, h := range state.Applied {
		if i >= len(g.Changes) && allowNewer {
			return nil
		}
		if i >= len(g.Changes) || !matches(h, g.Changes[i]) {
			return fmt.Errorf("migration history differs from source at applied version %d", h.Version)
		}
	}
	return nil
}

func matches(h History, c source.Change) bool {
	return h.Version == c.Version && h.Name == c.Name && h.UpSHA == c.Up.SHA && h.DownSHA == c.Down.SHA
}

func (db DB) checkOwners(ctx context.Context, q Queryer, g *source.Group, required bool) error {
	_, owners, _, _ := db.names()
	present, err := db.driver.Exists(ctx, q, db.driver.Metadata().Name("table_owners"))
	if err != nil || !present && !required {
		return err
	}
	for _, n := range g.Owned {
		var id string
		err := db.row(ctx, q, "SELECT group_id FROM "+owners+" WHERE schema_name=? AND table_name=?", n.Schema, n.Table).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) && !required {
			continue
		}
		if err != nil {
			return fmt.Errorf("table %s has no valid ownership record: %w", n, err)
		}
		if id != g.ID {
			return fmt.Errorf("table %s belongs to migration group %s", n, id)
		}
	}
	return nil
}

func (db DB) claim(ctx context.Context, q Queryer, g *source.Group, baseline int64) error {
	groups, owners, _, _ := db.names()
	conflict := db.driver.Metadata().ClaimConflict
	if _, err := db.exec(ctx, q, "INSERT INTO "+groups+"(group_id,baseline) VALUES(?,?)"+conflict, g.ID, baseline); err != nil {
		return err
	}
	for _, n := range g.Owned {
		if _, err := db.exec(ctx, q, "INSERT INTO "+owners+"(schema_name,table_name,group_id) VALUES(?,?,?)"+conflict, n.Schema, n.Table, g.ID); err != nil {
			return err
		}
	}
	return db.checkOwners(ctx, q, g, true)
}

func (db DB) record(ctx context.Context, q Queryer, id, direction string, c source.Change) error {
	_, _, h, _ := db.names()
	if direction == "up" {
		_, err := db.exec(ctx, q, "INSERT INTO "+h+"(group_id,version,name,up_sha,down_sha,applied_at,up_sql,down_sql) VALUES(?,?,?,?,?,?,?,?)",
			id, c.Version, c.Name, c.Up.SHA, c.Down.SHA, time.Now().UTC().Format(time.RFC3339Nano), c.Up.Text, c.Down.Text)
		return err
	}
	res, err := db.exec(ctx, q, "DELETE FROM "+h+" WHERE group_id=? AND version=?", id, c.Version)
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return errors.New("the applied version disappeared during rollback")
	}
	return nil
}
