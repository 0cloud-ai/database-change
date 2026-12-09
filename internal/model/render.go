package model

import (
	"fmt"
	"slices"
	"strings"
)

func (s Schema) CheckReferences() error { return s.references() }

func ReadSnapshot(d Dialect, definitions map[Name][]Statement) (Schema, error) {
	s := Schema{}
	names := make([]Name, 0, len(definitions))
	for n := range definitions {
		names = append(names, n)
	}
	slices.SortFunc(names, func(a, b Name) int { return strings.Compare(a.String(), b.String()) })
	for _, n := range names {
		statements := definitions[n]
		if len(statements) == 0 {
			return nil, fmt.Errorf("missing CREATE TABLE for %s", n)
		}
		p := &parser{d: d, t: statements[0].tokens}
		p.need("create")
		p.need("table")
		p.createTable(s)
		if p.err != nil {
			return nil, fmt.Errorf("%s.sql:%d: %w", n, statements[0].Line, p.err)
		}
		if s[n] == nil || p.i != len(p.t) {
			return nil, fmt.Errorf("%s.sql must begin with CREATE TABLE %s", n, n)
		}
	}
	for _, n := range names {
		for _, stmt := range definitions[n][1:] {
			p := &parser{d: d, t: stmt.tokens}
			switch {
			case p.take("create"):
				unique := p.take("unique")
				p.need("index")
				i := p.i
				_ = p.name()
				p.need("on")
				if p.name() != n {
					p.fail("index target must be %s", n)
				}
				p.i = i
				p.createIndex(s, unique)
			case p.take("alter"):
				p.need("table")
				if p.name() != n {
					p.fail("constraint target must be %s", n)
				}
				p.need("add")
				if err := addConstraint(d, s[n], p.constraint("")); err != nil {
					p.fail("%v", err)
				}
			default:
				p.fail("expected CREATE INDEX or ALTER TABLE ADD constraint")
			}
			if p.err != nil {
				return nil, fmt.Errorf("%s.sql:%d: %w", n, stmt.Line, p.err)
			}
			if p.i != len(p.t) {
				return nil, fmt.Errorf("%s.sql:%d: unsupported clause %q", n, stmt.Line, p.peek().text)
			}
		}
	}
	return s, s.CheckReferences()
}

func (d Dialect) columns(cols []string) string {
	parts := make([]string, len(cols))
	for i, col := range cols {
		parts[i] = d.Quote(col)
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func (d Dialect) renderKey(key Constraint) string {
	s := ""
	if key.Name != "" && !(d == MySQL && key.Kind == "PRIMARY KEY") {
		s = "CONSTRAINT " + d.Quote(key.Name) + " "
	}
	if key.Kind == "CHECK" {
		return s + "CHECK (" + key.Check + ")"
	}
	s += key.Kind + " " + d.columns(key.Columns)
	if key.Ref.Table != "" {
		s += " REFERENCES " + d.Qualified(key.Ref) + " " + d.columns(key.RefCols)
		if key.Delete != "" {
			s += " ON DELETE " + key.Delete
		}
		if key.Update != "" {
			s += " ON UPDATE " + key.Update
		}
	}
	return s
}

func (d Dialect) TableSQL(table *Table) (create string, indexes, foreign []string) {
	var parts []string
	for _, col := range table.Columns {
		kind := col.Type
		if col.Identity == "serial" {
			kind = "serial"
			if col.Type == "bigint" {
				kind = "bigserial"
			}
		}
		line := d.Quote(col.Name) + " " + kind
		if col.Identity == "always" || col.Identity == "by default" {
			line += " GENERATED " + strings.ToUpper(col.Identity) + " AS IDENTITY"
		}
		if col.NotNull {
			line += " NOT NULL"
		}
		if col.Default != "" {
			line += " DEFAULT " + col.Default
		}
		switch col.Identity {
		case "autoincrement":
			line += " PRIMARY KEY AUTOINCREMENT"
		case "auto_increment":
			line += " AUTO_INCREMENT"
		}
		parts = append(parts, line)
	}
	for _, key := range table.Constraints {
		if d == SQLite && key.Kind == "PRIMARY KEY" && len(key.Columns) == 1 &&
			table.Columns[table.col(key.Columns[0])].Identity == "autoincrement" {
			continue
		}
		if key.Kind == "FOREIGN KEY" && d != SQLite {
			foreign = append(foreign, "ALTER TABLE "+d.Qualified(table.Name)+" ADD "+d.renderKey(key)+";")
		} else {
			parts = append(parts, d.renderKey(key))
		}
	}
	create = "CREATE TABLE " + d.Qualified(table.Name) + " (\n    " + strings.Join(parts, ",\n    ") + "\n)"
	if d == MySQL {
		create += " ENGINE=InnoDB"
	}
	if table.Options != "" {
		create += " " + table.Options
	}
	for _, i := range table.Indexes {
		unique := ""
		if i.Unique {
			unique = "UNIQUE "
		}
		indexes = append(indexes, "CREATE "+unique+"INDEX "+d.Quote(i.Name)+" ON "+d.Qualified(table.Name)+" "+d.columns(i.Columns)+";")
	}
	return create + ";", indexes, foreign
}

func (d Dialect) DropSQL(schema Schema) ([]string, error) {
	tables := schema.Tables()
	if d == Postgres {
		names := make([]string, len(tables))
		for i, t := range tables {
			names[i] = d.Qualified(t.Name)
		}
		return []string{"DROP TABLE " + strings.Join(names, ", ") + ";"}, nil
	}
	var out []string
	if d == MySQL {
		for _, t := range tables {
			for _, key := range t.Constraints {
				if key.Kind == "FOREIGN KEY" {
					out = append(out, "ALTER TABLE "+d.Qualified(t.Name)+" DROP FOREIGN KEY "+d.Quote(key.Name)+";")
				}
			}
		}
		names := make([]string, len(tables))
		for i, t := range tables {
			names[i] = d.Qualified(t.Name)
		}
		return append(out, "DROP TABLE "+strings.Join(names, ", ")+";"), nil
	}
	removed := map[Name]bool{}
	for len(removed) < len(tables) {
		var candidate *Table
		for _, t := range tables {
			if removed[t.Name] {
				continue
			}
			blocked := false
			for _, other := range tables {
				if removed[other.Name] || other == t {
					continue
				}
				for _, key := range other.Constraints {
					blocked = blocked || key.Ref == t.Name
				}
			}
			if !blocked {
				candidate = t
				break
			}
		}
		if candidate == nil {
			return nil, fmt.Errorf("cyclic SQLite foreign keys prevent generating a baseline rollback")
		}
		out = append(out, "DROP TABLE "+d.Qualified(candidate.Name)+";")
		removed[candidate.Name] = true
	}
	return out, nil
}
