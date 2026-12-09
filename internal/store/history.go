package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/0cloud-ai/database-change/internal/model"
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

func (db DB) State(ctx context.Context, q Queryer, id string) (State, error) {
	out := State{Group: id, Applied: []History{}}
	g, _, h, j := db.names()
	metadata := model.Name{Table: g}
	if db.Dialect == model.Postgres {
		metadata = model.Name{Schema: "dbchange", Table: "groups"}
	}
	present, err := db.exists(ctx, q, metadata)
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
	if db.Dialect == model.MySQL {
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
	name := model.Name{Table: owners}
	if db.Dialect == model.Postgres {
		name = model.Name{Schema: "dbchange", Table: "table_owners"}
	}
	present, err := db.exists(ctx, q, name)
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
	groupSuffix, ownerSuffix := " ON CONFLICT DO NOTHING", " ON CONFLICT DO NOTHING"
	if db.Dialect == model.MySQL {
		groupSuffix, ownerSuffix = " ON DUPLICATE KEY UPDATE group_id=group_id", " ON DUPLICATE KEY UPDATE group_id=group_id"
	}
	if _, err := db.exec(ctx, q, "INSERT INTO "+groups+"(group_id,baseline) VALUES(?,?)"+groupSuffix, g.ID, baseline); err != nil {
		return err
	}
	for _, n := range g.Owned {
		if _, err := db.exec(ctx, q, "INSERT INTO "+owners+"(schema_name,table_name,group_id) VALUES(?,?,?)"+ownerSuffix, n.Schema, n.Table, g.ID); err != nil {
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

func (db DB) Plan(ctx context.Context, q Queryer, g *source.Group, state State, direction string, steps int) ([]source.Change, error) {
	if state.Journal != nil {
		return nil, fmt.Errorf("MySQL migration %d has unresolved DDL; run repair", state.Journal.Version)
	}
	if err := checkHistory(state, g, false); err != nil {
		return nil, err
	}
	if err := db.checkOwners(ctx, q, g, false); err != nil {
		return nil, err
	}
	applied := len(state.Applied)
	switch direction {
	case "up":
		if steps < 0 {
			return nil, errors.New("steps must be positive")
		}
		end := len(g.Changes)
		if steps > 0 && steps < end-applied {
			end = applied + steps
		}
		return g.Changes[applied:end], nil
	case "down":
		if steps < 1 || steps > applied {
			return nil, errors.New("rollback steps exceed applied versions or are not positive")
		}
		start := applied - steps
		if state.Baseline != 0 && (start == 0 || g.Changes[start-1].Version < state.Baseline) {
			return nil, fmt.Errorf("rollback would cross adoption baseline %d", state.Baseline)
		}
		changes := slices.Clone(g.Changes[start:applied])
		slices.Reverse(changes)
		return changes, nil
	default:
		return nil, errors.New("direction must be up or down")
	}
}

func (db DB) applySQL(ctx context.Context, q Queryer, script source.Script) error {
	for i, stmt := range script.Statements {
		effect := script.Effects[i]
		if db.Dialect == model.SQLite {
			for _, name := range stmt.DroppedTables(db.Dialect) {
				var unsafe bool
				err := db.row(ctx, q, "SELECT EXISTS(SELECT 1 FROM main.sqlite_schema t, pragma_foreign_key_list(t.name) f WHERE t.type='table' AND t.name<>? AND f.[table]=? AND f.on_delete IN ('CASCADE','SET NULL','SET DEFAULT'))", name.Table, name.Table).Scan(&unsafe)
				if err != nil {
					return err
				}
				if unsafe {
					return fmt.Errorf("%s:%d: dropping %s would affect data in another table", script.Path, stmt.Line, name)
				}
			}
		}
		if effect != nil {
			if err := db.checkDML(ctx, q, effect); err != nil {
				return fmt.Errorf("%s:%d: %w", script.Path, stmt.Line, err)
			}
		}
		res, err := q.ExecContext(ctx, stmt.SQL)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", script.Path, stmt.Line, err)
		}
		if effect != nil {
			count, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if count != 1 {
				return fmt.Errorf("%s:%d: expected one affected row, got %d", script.Path, stmt.Line, count)
			}
		}
	}
	return nil
}

func (db DB) apply(ctx context.Context, q Queryer, id, direction string, c source.Change) error {
	script := c.Up
	if direction == "down" {
		script = c.Down
	}
	if err := db.applySQL(ctx, q, script); err != nil {
		return err
	}
	return db.record(ctx, q, id, direction, c)
}

func (db DB) applyMySQL(ctx context.Context, s session, id, direction string, c source.Change) error {
	script := c.Up
	if direction == "down" {
		script = c.Down
	}
	if script.Effects[0] != nil {
		return s.tx(ctx, func(tx Queryer) error { return db.apply(ctx, tx, id, direction, c) })
	}
	_, _, _, j := db.names()
	if err := s.tx(ctx, func(tx Queryer) error {
		_, err := db.exec(ctx, tx, "INSERT INTO "+j+"(group_id,version,direction,up_sha,down_sha) VALUES(?,?,?,?,?)", id, c.Version, direction, c.Up.SHA, c.Down.SHA)
		return err
	}); err != nil {
		return err
	}
	if err := db.applySQL(ctx, s.conn, script); err != nil {
		return fmt.Errorf("MySQL migration %d interrupted; inspect and run repair: %w", c.Version, err)
	}
	return s.tx(ctx, func(tx Queryer) error {
		if err := db.record(ctx, tx, id, direction, c); err != nil {
			return err
		}
		_, err := db.exec(ctx, tx, "DELETE FROM "+j+" WHERE group_id=?", id)
		return err
	})
}

func (db DB) Run(ctx context.Context, g *source.Group, direction string, steps int, wait time.Duration) error {
	return db.run(ctx, g, direction, wait, func(ctx context.Context, q Queryer, state State) ([]source.Change, error) {
		return db.Plan(ctx, q, g, state, direction, steps)
	})
}

func (db DB) run(ctx context.Context, g *source.Group, direction string, wait time.Duration, plan func(context.Context, Queryer, State) ([]source.Change, error)) error {
	return db.WithWrite(ctx, g.ID, wait, func(s session) error {
		execute := func(q Queryer, perVersion bool) error {
			state, err := db.State(ctx, q, g.ID)
			if err != nil {
				return err
			}
			selected, err := plan(ctx, q, state)
			if err != nil || len(selected) == 0 {
				return err
			}
			if direction == "up" {
				claim := func(scope Queryer) error { return db.claim(ctx, scope, g, 0) }
				if perVersion {
					err = s.tx(ctx, claim)
				} else {
					err = claim(q)
				}
			} else {
				// A rollback checks owned tables recorded by the versions it touches.
				err = db.checkOwners(ctx, q, g, false)
			}
			if err != nil {
				return err
			}
			for _, c := range selected {
				switch {
				case db.Dialect == model.MySQL:
					err = db.applyMySQL(ctx, s, g.ID, direction, c)
				case perVersion:
					err = s.tx(ctx, func(tx Queryer) error { return db.apply(ctx, tx, g.ID, direction, c) })
				default:
					err = db.apply(ctx, q, g.ID, direction, c)
				}
				if err != nil {
					return fmt.Errorf("group %s %s %d: %w", g.ID, direction, c.Version, err)
				}
			}
			return nil
		}
		if db.Dialect == model.SQLite {
			return s.tx(ctx, func(tx Queryer) error { return execute(tx, false) })
		}
		return execute(s.conn, true)
	})
}

func (db DB) Adopt(ctx context.Context, g *source.Group, version int64, wait time.Duration) error {
	if len(g.Changes) == 0 || g.Changes[0].Version != version {
		return errors.New("adopt requires the first migration version")
	}
	c := g.Changes[0]
	if len(c.After) == 0 {
		return errors.New("an adoption baseline must establish a table")
	}
	for _, effect := range c.Up.Effects {
		if effect != nil {
			return errors.New("adoption baselines must contain only schema changes")
		}
	}
	names := make([]model.Name, 0, len(c.After))
	for _, t := range c.After.Tables() {
		names = append(names, t.Name)
	}
	return db.WithWrite(ctx, g.ID, wait, func(s session) error {
		return s.tx(ctx, func(tx Queryer) error {
			state, err := db.State(ctx, tx, g.ID)
			if err != nil {
				return err
			}
			if state.Journal != nil {
				return errors.New("resolve interrupted migration before adoption")
			}
			if len(state.Applied) > 0 {
				if state.Baseline == version && matches(state.Applied[0], c) {
					return nil
				}
				return errors.New("group already has a migration history")
			}
			if err = db.lockTables(ctx, tx, names); err != nil {
				return err
			}
			found, err := db.Inspect(ctx, tx, names, true)
			if err != nil {
				return err
			}
			if err = found.Diff(c.After); err != nil {
				return fmt.Errorf("live database differs from baseline: %w", err)
			}
			if err = db.claim(ctx, tx, g, version); err != nil {
				return err
			}
			groups, _, _, _ := db.names()
			if _, err = db.exec(ctx, tx, "UPDATE "+groups+" SET baseline=? WHERE group_id=?", version, g.ID); err != nil {
				return err
			}
			return db.record(ctx, tx, g.ID, "up", c)
		})
	})
}

func (db DB) Repair(ctx context.Context, g *source.Group, wait time.Duration) error {
	if db.Dialect != model.MySQL {
		return errors.New("repair only applies to interrupted MySQL DDL")
	}
	return db.WithWrite(ctx, g.ID, wait, func(s session) error {
		return s.tx(ctx, func(q Queryer) error {
			state, err := db.State(ctx, q, g.ID)
			if err != nil || state.Journal == nil {
				return err
			}
			if err := checkHistory(state, g, false); err != nil {
				return err
			}
			journal := state.Journal
			i := slices.IndexFunc(g.Changes, func(c source.Change) bool { return c.Version == journal.Version })
			if i < 0 || g.Changes[i].Up.SHA != journal.UpSHA || g.Changes[i].Down.SHA != journal.DownSHA {
				return errors.New("interrupted migration source differs from journal")
			}
			if journal.Direction != "up" && journal.Direction != "down" ||
				journal.Direction == "up" && i != len(state.Applied) ||
				journal.Direction == "down" && i != len(state.Applied)-1 {
				return errors.New("journal is inconsistent with migration history")
			}
			c := g.Changes[i]
			pre, post := model.Schema{}, c.After
			if i > 0 {
				pre = g.Changes[i-1].After
			}
			if journal.Direction == "down" {
				pre, post = post, pre
			}
			actual, err := db.Inspect(ctx, q, g.Owned, false)
			if err != nil {
				return err
			}
			before, after := matchesMySQLSchema(actual, pre), matchesMySQLSchema(actual, post)
			if before == after {
				return errors.New("actual database is between journal states or ambiguous; restore either schema state before repair")
			}
			if after {
				if err := db.record(ctx, q, g.ID, journal.Direction, c); err != nil {
					return err
				}
			}
			_, _, _, j := db.names()
			_, err = db.exec(ctx, q, "DELETE FROM "+j+" WHERE group_id=?", g.ID)
			return err
		})
	})
}

// Unspecified MySQL table charset/collation inherit database defaults.
func matchesMySQLSchema(actual, expected model.Schema) bool {
	actual = actual.Clone()
	for name, table := range expected {
		if table.Options == "" && actual[name] != nil {
			actual[name].Options = ""
		}
	}
	return actual.Diff(expected) == nil
}
