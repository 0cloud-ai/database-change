package model

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type Dialect string

const (
	Postgres Dialect = "postgres"
	MySQL    Dialect = "mysql"
	SQLite   Dialect = "sqlite"
)

func (d Dialect) Valid() bool { return d == Postgres || d == MySQL || d == SQLite }

var identifier = regexp.MustCompile("^[a-z][a-z0-9_]{0,62}$")

func Identifier(s string) bool { return identifier.MatchString(s) }

type Name struct {
	Schema string `json:"schema,omitempty"`
	Table  string `json:"table"`
}

func (n Name) String() string {
	if n.Schema == "" {
		return n.Table
	}
	return n.Schema + "." + n.Table
}

func (d Dialect) Name(parts ...string) (Name, error) {
	var n Name
	switch d {
	case Postgres:
		n.Schema = "public"
	case SQLite:
		n.Schema = "main"
	}
	if len(parts) == 1 {
		n.Table = parts[0]
	} else if len(parts) == 2 {
		n.Schema, n.Table = parts[0], parts[1]
	}
	if !Identifier(n.Table) || n.Schema != "" && !Identifier(n.Schema) {
		return Name{}, fmt.Errorf("invalid table name %q", strings.Join(parts, "."))
	}
	if n.Schema == "dbchange" || strings.HasPrefix(n.Table, "_dbchange_") ||
		d == MySQL && n.Schema != "" || d == SQLite && n.Schema != "main" {
		return Name{}, fmt.Errorf("table %q lies outside the supported database namespace", n)
	}
	return n, nil
}

func (d Dialect) Quote(identifier string) string {
	q := "\""
	if d == MySQL {
		q = string(rune(96))
	}
	return q + strings.ReplaceAll(identifier, q, q+q) + q
}

func (d Dialect) Qualified(n Name) string {
	if n.Schema == "" {
		return d.Quote(n.Table)
	}
	return d.Quote(n.Schema) + "." + d.Quote(n.Table)
}

type Column struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	NotNull  bool   `json:"not_null,omitempty"`
	Default  string `json:"default,omitempty"`
	Identity string `json:"identity,omitempty"`
}

type Constraint struct {
	Name    string   `json:"name,omitempty"`
	Kind    string   `json:"kind"`
	Columns []string `json:"columns,omitempty"`
	Ref     Name     `json:"references,omitzero"`
	RefCols []string `json:"reference_columns,omitempty"`
	Delete  string   `json:"on_delete,omitempty"`
	Update  string   `json:"on_update,omitempty"`
	Check   string   `json:"check,omitempty"`
}

type Index struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
	Unique  bool     `json:"unique,omitempty"`
}

type Table struct {
	Name        Name         `json:"name"`
	Columns     []Column     `json:"columns"`
	Constraints []Constraint `json:"constraints,omitempty"`
	Indexes     []Index      `json:"indexes,omitempty"`
	Options     string       `json:"options,omitempty"`
}

type Schema map[Name]*Table

func (s Schema) Clone() Schema {
	out := Schema{}
	for n, table := range s {
		copy := *table
		copy.Columns = slices.Clone(table.Columns)
		copy.Constraints = slices.Clone(table.Constraints)
		copy.Indexes = slices.Clone(table.Indexes)
		out[n] = &copy
	}
	return out
}

func (s Schema) Tables() []*Table {
	tables := make([]*Table, 0, len(s))
	for _, t := range s {
		tables = append(tables, t)
	}
	slices.SortFunc(tables, func(a, b *Table) int { return strings.Compare(a.Name.String(), b.Name.String()) })
	return tables
}

func (s Schema) Diff(target Schema) error {
	for _, t := range s.Tables() {
		want := target[t.Name]
		if want == nil {
			return fmt.Errorf("unexpected table %s", t.Name)
		}
		if !slices.Equal(t.Columns, want.Columns) {
			for i, col := range t.Columns {
				if i >= len(want.Columns) || col != want.Columns[i] {
					return fmt.Errorf("table %s column %s differs at position %d", t.Name, col.Name, i+1)
				}
			}
			return fmt.Errorf("table %s is missing columns", t.Name)
		}
		if canonical(t.Constraints) != canonical(want.Constraints) {
			return fmt.Errorf("table %s constraints differ", t.Name)
		}
		if canonical(t.Indexes) != canonical(want.Indexes) {
			return fmt.Errorf("table %s indexes differ", t.Name)
		}
		if t.Options != want.Options {
			return fmt.Errorf("table %s options differ", t.Name)
		}
	}
	for _, t := range target.Tables() {
		if s[t.Name] == nil {
			return fmt.Errorf("missing table %s", t.Name)
		}
	}
	return nil
}

func canonical[T Constraint | Index](items []T) string {
	list := make([]string, 0, len(items))
	for _, item := range items {
		value, _ := json.Marshal(item)
		list = append(list, string(value))
	}
	slices.Sort(list)
	return strings.Join(list, "\n")
}

func (t *Table) col(name string) int {
	return slices.IndexFunc(t.Columns, func(c Column) bool { return c.Name == name })
}

func (t *Table) primary() []string {
	for _, key := range t.Constraints {
		if key.Kind == "PRIMARY KEY" {
			return key.Columns
		}
	}
	return nil
}
