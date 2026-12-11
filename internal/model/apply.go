package model

import (
	"fmt"
	"slices"
	"strings"
)

type Effect struct {
	Table  Name              `json:"table"`
	Insert bool              `json:"insert"`
	Values map[string]string `json:"values"`
	Keys   []string          `json:"primary_key"`
}

func (e *Effect) Opposite(other *Effect) bool {
	if other == nil || e.Table != other.Table || e.Insert == other.Insert ||
		!slices.Equal(e.Keys, other.Keys) || len(e.Values) != len(other.Values) {
		return false
	}
	for key, value := range e.Values {
		if other.Values[key] != value {
			return false
		}
	}
	return true
}

func (s Schema) Apply(d Dialect, stmt Statement) (*Effect, error) {
	p := &parser{d: d, t: stmt.tokens}
	var effect *Effect
	switch {
	case p.take("create"):
		switch {
		case p.take("table"):
			p.createTable(s)
		case p.take("unique"):
			p.need("index")
			p.createIndex(s, true)
		case p.take("index"):
			p.createIndex(s, false)
		default:
			p.fail("unsupported CREATE operation")
		}
	case p.take("alter"):
		p.need("table")
		p.alter(s)
	case p.take("drop"):
		switch {
		case p.take("table"):
			for {
				name := p.name()
				if s[name] == nil {
					p.fail("unknown table %s", name)
				}
				delete(s, name)
				if p.d == SQLite || !p.take(",") || p.err != nil {
					break
				}
			}
		case p.take("index"):
			p.dropIndex(s)
		default:
			p.fail("unsupported DROP operation")
		}
	case p.take("insert"):
		effect = p.insert(s)
	case p.take("delete"):
		effect = p.delete(s)
	default:
		p.fail("unsupported or statically irreversible operation %q", p.peek().text)
	}
	if p.err == nil && p.i != len(p.t) {
		p.fail("unsupported clause %q", p.peek().text)
	}
	if p.err == nil && d != SQLite {
		p.err = s.references()
	}
	if p.err != nil {
		return nil, fmt.Errorf("line %d: %w", stmt.Line, p.err)
	}
	return effect, nil
}

func (p *parser) createTable(s Schema) {
	n := p.name()
	t := &Table{Name: n}
	if s[n] != nil {
		p.fail("table %s already exists", n)
	}
	p.need("(")
	var keys []Constraint
	for p.err == nil {
		switch p.peek().text {
		case "constraint", "primary", "unique", "foreign", "check":
			keys = append(keys, p.constraint(""))
		case "key", "index":
			if p.d != MySQL {
				p.fail("inline indexes require MySQL")
				break
			}
			p.i++
			t.Indexes = append(t.Indexes, Index{Name: p.ident(), Columns: p.names()})
		default:
			col, constraints := p.column()
			if t.col(col.Name) >= 0 {
				p.fail("duplicate column %s.%s", n, col.Name)
			}
			t.Columns = append(t.Columns, col)
			keys = append(keys, constraints...)
		}
		if !p.take(",") {
			break
		}
	}
	p.need(")")
	if len(t.Columns) == 0 {
		p.fail("table %s needs at least one column", n)
	}
	for _, key := range keys {
		if err := addConstraint(p.d, t, key); err != nil {
			p.fail("%v", err)
		}
	}
	if p.d == MySQL {
		options := map[string]string{}
		for p.err == nil && p.i < len(p.t) {
			p.take("default")
			switch {
			case p.take("engine"):
				p.take("=")
				if engine := p.ident(); engine != "innodb" {
					p.fail("only InnoDB tables are supported")
				}
			case p.take("auto_increment"):
				p.take("=")
				_ = p.literal()
			case p.take("charset"):
				p.take("=")
				options["CHARSET"] = p.ident()
			case p.take("character"):
				p.need("set")
				p.take("=")
				options["CHARSET"] = p.ident()
			case p.take("collate"):
				p.take("=")
				options["COLLATE"] = p.ident()
			default:
				p.fail("unsupported MySQL table option %q", p.peek().text)
			}
		}
		for _, opt := range []string{"CHARSET", "COLLATE"} {
			if options[opt] != "" {
				if t.Options != "" {
					t.Options += " "
				}
				t.Options += opt + "=" + options[opt]
			}
		}
	}
	if p.d == SQLite {
		switch {
		case p.take("strict"):
			t.Options = "STRICT"
		case p.take("without"):
			p.need("rowid")
			t.Options = "WITHOUT ROWID"
		}
	}
	if p.err == nil {
		s[n] = t
	}
}

func (p *parser) createIndex(s Schema, unique bool) {
	index := p.name()
	p.need("on")
	n := p.name()
	if p.d == Postgres && p.take("using") {
		p.need("btree")
	}
	columns := p.names()
	t := s[n]
	if t == nil {
		p.fail("unknown table %s", n)
		return
	}
	for _, other := range s {
		if other.Name != n && (p.d == MySQL || other.Name.Schema != n.Schema) {
			continue
		}
		for _, existing := range other.Indexes {
			if existing.Name == index.Table {
				p.fail("index %s already exists", index)
			}
		}
	}
	if p.err == nil {
		t.Indexes = append(t.Indexes, Index{Name: index.Table, Columns: columns, Unique: unique})
	}
}

func (p *parser) dropIndex(s Schema) {
	n := p.name()
	var owner Name
	if p.d == MySQL {
		p.need("on")
		owner = p.name()
	}
	p.dropTableIndex(s, n.Table, n.Schema, owner)
}

func (p *parser) dropTableIndex(s Schema, index, schema string, owner Name) {
	for name, table := range s {
		if owner.Table != "" && owner != name || owner.Table == "" && schema != name.Schema {
			continue
		}
		pos := slices.IndexFunc(table.Indexes, func(i Index) bool { return i.Name == index })
		if pos >= 0 {
			table.Indexes = slices.Delete(table.Indexes, pos, pos+1)
			return
		}
	}
	p.fail("unknown index %s", index)
}

func (p *parser) alter(s Schema) {
	n := p.name()
	t := s[n]
	if t == nil {
		p.fail("unknown table %s", n)
		return
	}
	for {
		switch {
		case p.take("rename"):
			if p.take("column") {
				old := p.ident()
				p.need("to")
				p.renameColumn(s, t, old, p.ident())
			} else {
				p.need("to")
				newName := p.name()
				if newName.Schema == "public" && n.Schema != "public" && p.d == Postgres {
					newName.Schema = n.Schema
				}
				if newName.Schema != n.Schema || s[newName] != nil {
					p.fail("invalid table rename %s to %s", n, newName)
					break
				}
				if p.err == nil {
					delete(s, n)
					s[newName], t.Name = t, newName
					for _, table := range s {
						for j, key := range table.Constraints {
							if key.Ref == n {
								table.Constraints[j].Ref = newName
							}
						}
					}
				}
			}
		case p.take("add"):
			p.take("column")
			switch p.peek().text {
			case "primary", "unique", "constraint", "foreign", "check":
				if p.d == SQLite {
					p.fail("SQLite requires rebuilding the table to add a table constraint")
				}
				if err := addConstraint(p.d, t, p.constraint("")); err != nil {
					p.fail("%v", err)
				}
			case "key", "index":
				if p.d != MySQL {
					p.fail("use CREATE INDEX for this dialect")
				}
				p.i++
				t.Indexes = append(t.Indexes, Index{Name: p.ident(), Columns: p.names()})
			default:
				c, keys := p.column()
				if t.col(c.Name) >= 0 {
					p.fail("column %s already exists", c.Name)
				}
				t.Columns = append(t.Columns, c)
				for _, key := range keys {
					if err := addConstraint(p.d, t, key); err != nil {
						p.fail("%v", err)
					}
				}
			}
		case p.take("drop"):
			switch {
			case p.take("index"):
				p.dropTableIndex(s, p.ident(), n.Schema, n)
			case p.take("constraint"):
				p.dropConstraint(t, p.ident())
			case p.take("foreign"):
				p.need("key")
				p.dropConstraint(t, p.ident())
			default:
				p.take("column")
				p.dropColumn(t, p.ident())
			}
		case p.take("alter"):
			p.take("column")
			col := p.ident()
			i := t.col(col)
			if i < 0 || p.d == SQLite {
				p.fail("unsupported ALTER COLUMN target %s", col)
				break
			}
			switch {
			case p.take("set"):
				if p.take("default") {
					t.Columns[i].Default = p.defaultValueFor(t.Columns[i].Type)
				} else {
					p.need("not")
					p.need("null")
					t.Columns[i].NotNull = true
				}
			case p.take("drop"):
				if p.take("default") {
					t.Columns[i].Default = ""
				} else {
					p.need("not")
					p.need("null")
					t.Columns[i].NotNull = false
				}
			case p.d == Postgres && p.take("type"):
				t.Columns[i].Type = p.typeName()
			default:
				p.fail("unsupported ALTER COLUMN operation")
			}
		case p.d == MySQL && p.take("modify"):
			p.take("column")
			c, keys := p.column()
			i := t.col(c.Name)
			if i < 0 || len(keys) != 0 {
				p.fail("unsupported MODIFY COLUMN target %s", c.Name)
				break
			}
			t.Columns[i] = c
		default:
			p.fail("unsupported ALTER TABLE operation %q", p.peek().text)
		}
		if p.err != nil || p.d == SQLite || !p.take(",") {
			return
		}
	}
}

func (p *parser) renameColumn(s Schema, t *Table, old, newName string) {
	i := t.col(old)
	if i < 0 || t.col(newName) >= 0 {
		p.fail("invalid column rename %s to %s", old, newName)
		return
	}
	for _, key := range t.Constraints {
		if key.Kind == "CHECK" {
			p.fail("column renames with check constraints are unsupported")
			return
		}
	}
	t.Columns[i].Name = newName
	replace := func(names []string) []string {
		out := slices.Clone(names)
		for i, name := range out {
			if name == old {
				out[i] = newName
			}
		}
		return out
	}
	for i, index := range t.Indexes {
		t.Indexes[i].Columns = replace(index.Columns)
	}
	for _, table := range s {
		for i, key := range table.Constraints {
			if table == t {
				table.Constraints[i].Columns = replace(key.Columns)
			}
			if key.Ref == t.Name {
				table.Constraints[i].RefCols = replace(key.RefCols)
			}
		}
	}
}

func (p *parser) dropConstraint(t *Table, n string) {
	i := slices.IndexFunc(t.Constraints, func(c Constraint) bool { return c.Name == n })
	if i < 0 {
		p.fail("unknown constraint %s", n)
		return
	}
	t.Constraints = slices.Delete(t.Constraints, i, i+1)
}

func (p *parser) dropColumn(t *Table, col string) {
	i := t.col(col)
	if i < 0 || len(t.Columns) < 2 {
		p.fail("cannot drop column %s", col)
		return
	}
	for _, key := range t.Constraints {
		if key.Kind == "CHECK" || slices.Contains(key.Columns, col) {
			p.fail("drop dependent constraints before dropping %s", col)
			return
		}
	}
	for _, index := range t.Indexes {
		if slices.Contains(index.Columns, col) {
			p.fail("drop dependent index %s before dropping %s", index.Name, col)
			return
		}
	}
	t.Columns = slices.Delete(t.Columns, i, i+1)
}

func (s Schema) references() error {
	for _, t := range s.Tables() {
		check := func(columns []string) error {
			for _, col := range columns {
				if t.col(col) < 0 {
					return fmt.Errorf("table %s has no column %s", t.Name, col)
				}
			}
			return nil
		}
		for _, index := range t.Indexes {
			if err := check(index.Columns); err != nil {
				return err
			}
		}
		for _, key := range t.Constraints {
			if err := check(key.Columns); err != nil {
				return err
			}
			if key.Ref.Table != "" {
				other := s[key.Ref]
				if other == nil || len(key.Columns) != len(key.RefCols) {
					return fmt.Errorf("invalid reference from %s to %s", t.Name, key.Ref)
				}
				unique := slices.Equal(other.primary(), key.RefCols)
				for _, candidate := range other.Constraints {
					unique = unique || candidate.Kind == "UNIQUE" && slices.Equal(candidate.Columns, key.RefCols)
				}
				for _, index := range other.Indexes {
					unique = unique || index.Unique && slices.Equal(index.Columns, key.RefCols)
				}
				if !unique {
					return fmt.Errorf("reference to %s must target a unique key", key.Ref)
				}
			}
		}
	}
	return nil
}

func (p *parser) seed(s Schema, n Name, values map[string]string, insertion bool) *Effect {
	t := s[n]
	if t == nil {
		p.fail("unknown seed target %s", n)
		return nil
	}
	primary := t.primary()
	if len(primary) == 0 || len(values) != len(t.Columns) {
		p.fail("seed operations require a primary key and values for every column")
	}
	for _, col := range t.Columns {
		value := values[col.Name]
		if value == "" || col.Identity != "" {
			p.fail("every seed column must have an explicit value and no generated identity")
		}
		if (col.NotNull || slices.Contains(primary, col.Name)) && value == "null" {
			p.fail("seed column %s must be non-null", col.Name)
		}
	}
	for _, table := range s {
		for _, key := range table.Constraints {
			if key.Ref == n && key.Delete != "" && key.Delete != "RESTRICT" {
				p.fail("seed table %s has a foreign key with cascading deletes", n)
			}
		}
	}
	if p.err != nil {
		return nil
	}
	return &Effect{n, insertion, values, slices.Clone(primary)}
}

func (p *parser) insert(s Schema) *Effect {
	p.need("into")
	n := p.name()
	cols := p.names()
	p.need("values")
	p.need("(")
	values := map[string]string{}
	for i, col := range cols {
		if i > 0 {
			p.need(",")
		}
		values[col] = p.literal()
	}
	p.need(")")
	return p.seed(s, n, values, true)
}

func (p *parser) delete(s Schema) *Effect {
	p.need("from")
	n := p.name()
	p.need("where")
	values := map[string]string{}
	for p.err == nil {
		col := p.ident()
		if _, ok := values[col]; ok {
			p.fail("repeated undo predicate on %s", col)
		}
		nullSafe := false
		switch {
		case p.take("="):
		case p.d == MySQL && p.take("<="):
			p.need(">")
			nullSafe = true
		case p.take("is"):
			nullSafe = true
			if p.d == SQLite && p.peek().text != "not" {
				break
			}
			p.need("not")
			p.need("distinct")
			p.need("from")
		default:
			p.fail("expected equality predicate")
		}
		values[col] = p.literal()
		if !nullSafe && strings.EqualFold(values[col], "null") {
			p.fail("NULL values require null-safe equality")
		}
		if !p.take("and") {
			break
		}
	}
	return p.seed(s, n, values, false)
}

// DroppedTables returns explicitly dropped tables for database-side dependency checks.
func (stmt Statement) DroppedTables(d Dialect) []Name {
	p := &parser{d: d, t: stmt.tokens}
	if !p.take("drop") || !p.take("table") {
		return nil
	}
	names := []Name{p.name()}
	for p.take(",") && p.err == nil {
		names = append(names, p.name())
	}
	if p.err != nil {
		return nil
	}
	return names
}
