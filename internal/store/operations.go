package store

import (
	"context"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/0cloud-ai/database-change/internal/database"
	"github.com/0cloud-ai/database-change/internal/model"
	"github.com/0cloud-ai/database-change/internal/source"
)

// Operation is either a SQL statement or a check on its transaction.
type Operation struct {
	Kind          string        `json:"kind"`
	SQL           string        `json:"sql"`
	Args          []any         `json:"args,omitempty"`
	ExpectedRows  int           `json:"expected_affected_rows,omitempty"`
	ExpectedOwner string        `json:"expected_owner,omitempty"`
	Version       int64         `json:"version,omitempty"`
	File          string        `json:"file,omitempty"`
	Line          int           `json:"line,omitempty"`
	SeedGuard     *model.Effect `json:"seed_guard,omitempty"`
	DropGuard     []model.Name  `json:"drop_guard,omitempty"`
	statement     model.Statement
}

type Batch struct {
	Transactional bool        `json:"transactional"`
	Operations    []Operation `json:"operations"`
}

type clockArgument struct {
	Runtime string `json:"runtime"`
}

func (db DB) metadataSQL(sql string, args ...any) Operation {
	return Operation{Kind: "metadata", SQL: db.driver.Bind(sql), Args: args}
}

func (db DB) claimOperations(g *source.Group, baseline int64) []Operation {
	groups, owners, _, _ := db.names()
	conflict := db.driver.Metadata().ClaimConflict
	ops := []Operation{db.metadataSQL("INSERT INTO "+groups+"(group_id,baseline) VALUES(?,?)"+conflict, g.ID, baseline)}
	for _, n := range g.Owned {
		ops = append(ops, db.metadataSQL("INSERT INTO "+owners+"(schema_name,table_name,group_id) VALUES(?,?,?)"+conflict, n.Schema, n.Table, g.ID))
	}
	for _, n := range g.Owned {
		check := db.metadataSQL("SELECT group_id FROM "+owners+" WHERE schema_name=? AND table_name=?", n.Schema, n.Table)
		check.Kind, check.ExpectedOwner = "check_owner", g.ID
		ops = append(ops, check)
	}
	return ops
}

func (db DB) historyOperation(id, direction string, c source.Change) Operation {
	_, _, history, _ := db.names()
	if direction == "up" {
		return db.metadataSQL("INSERT INTO "+history+"(group_id,version,name,up_sha,down_sha,applied_at,up_sql,down_sql) VALUES(?,?,?,?,?,?,?,?)",
			id, c.Version, c.Name, c.Up.SHA, c.Down.SHA, clockArgument{"utc_rfc3339"}, c.Up.Text, c.Down.Text)
	}
	op := db.metadataSQL("DELETE FROM "+history+" WHERE group_id=? AND version=?", id, c.Version)
	op.ExpectedRows = 1
	return op
}

func (db DB) clearJournal(id string) Operation {
	_, _, _, journal := db.names()
	return db.metadataSQL("DELETE FROM "+journal+" WHERE group_id=?", id)
}

func (db DB) migrationBatches(g *source.Group, selected Selection) ([]Batch, error) {
	batches := []Batch{}
	if len(selected.Changes) == 0 {
		return batches, nil
	}
	if selected.Direction == "up" {
		batches = append(batches, Batch{true, db.claimOperations(g, 0)})
	}
	for _, c := range selected.Changes {
		script := c.Up
		if selected.Direction == "down" {
			script = c.Down
		}
		if !utf8.ValidString(c.Up.Text) || !utf8.ValidString(c.Down.Text) {
			return nil, fmt.Errorf("migration %d scripts must be UTF-8", c.Version)
		}
		ops := make([]Operation, 0, len(script.Statements)+1)
		for i, stmt := range script.Statements {
			op := Operation{Kind: "migration", SQL: stmt.SQL, Version: c.Version, File: script.Path,
				Line: stmt.Line, SeedGuard: script.Effects[i], statement: stmt}
			if op.SeedGuard != nil {
				op.ExpectedRows = 1
			}
			if _, guarded := db.driver.(database.StatementGuard); guarded {
				op.DropGuard = stmt.DroppedTables(db.Dialect)
			}
			ops = append(ops, op)
		}
		history := db.historyOperation(g.ID, selected.Direction, c)
		history.Version = c.Version
		if db.driver.Mode() == database.JournaledDDL && script.Effects[0] == nil {
			_, _, _, journal := db.names()
			begin := db.metadataSQL("INSERT INTO "+journal+"(group_id,version,direction,up_sha,down_sha) VALUES(?,?,?,?,?)",
				g.ID, c.Version, selected.Direction, c.Up.SHA, c.Down.SHA)
			batches = append(batches, Batch{true, []Operation{begin}}, Batch{false, ops},
				Batch{true, []Operation{history, db.clearJournal(g.ID)}})
		} else {
			batches = append(batches, Batch{true, append(ops, history)})
		}
	}
	if db.driver.Mode() == database.AtomicBatch {
		var combined []Operation
		for _, batch := range batches {
			combined = append(combined, batch.Operations...)
		}
		return []Batch{{true, combined}}, nil
	}
	return batches, nil
}

func (db DB) applyOperations(ctx context.Context, q Queryer, ops []Operation, direction string) error {
	for _, op := range ops {
		if err := db.applyOperation(ctx, q, op); err != nil {
			if op.File != "" {
				err = fmt.Errorf("%s:%d: %w", op.File, op.Line, err)
			}
			if op.Version != 0 && direction != "" {
				err = fmt.Errorf("%s %d: %w", direction, op.Version, err)
			}
			return err
		}
	}
	return nil
}

func (db DB) applyOperation(ctx context.Context, q Queryer, op Operation) error {
	if op.Kind == "check_owner" {
		var owner string
		if err := q.QueryRowContext(ctx, op.SQL, op.Args...).Scan(&owner); err != nil {
			return err
		}
		if owner != op.ExpectedOwner {
			return fmt.Errorf("table %s.%s belongs to migration group %s", op.Args[0], op.Args[1], owner)
		}
		return nil
	}
	if len(op.DropGuard) != 0 {
		if err := db.driver.(database.StatementGuard).CheckStatement(ctx, q, op.statement); err != nil {
			return err
		}
	}
	if op.SeedGuard != nil {
		if err := db.checkDML(ctx, q, op.SeedGuard); err != nil {
			return err
		}
	}
	args := op.Args
	for i, arg := range op.Args {
		if _, clock := arg.(clockArgument); clock {
			args = slices.Clone(op.Args)
			args[i] = time.Now().UTC().Format(time.RFC3339Nano)
		}
	}
	res, err := q.ExecContext(ctx, op.SQL, args...)
	if err != nil || op.ExpectedRows == 0 {
		return err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if count != int64(op.ExpectedRows) {
		if op.Kind == "metadata" {
			return fmt.Errorf("the applied version disappeared during rollback")
		}
		return fmt.Errorf("expected one affected row, got %d", count)
	}
	return nil
}
