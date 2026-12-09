package model

import (
	"fmt"
	"slices"
	"strings"
)

type parser struct {
	d   Dialect
	t   []token
	i   int
	err error
}

func (p *parser) fail(format string, args ...any) {
	if p.err == nil {
		p.err = fmt.Errorf(format, args...)
	}
}

func (p *parser) peek() token {
	if p.i < len(p.t) {
		return p.t[p.i]
	}
	return token{}
}

func (p *parser) take(s string) bool {
	t := p.peek()
	if (t.kind == 'w' || t.kind == 'p') && t.text == s {
		p.i++
		return true
	}
	return false
}

func (p *parser) need(s string) {
	if !p.take(s) {
		p.fail("expected %s, found %q", s, p.peek().text)
	}
}

func (p *parser) ident() string {
	t := p.peek()
	if (t.kind != 'w' && t.kind != 'i') || !Identifier(t.text) {
		p.fail("expected a lowercase identifier, found %q", t.text)
		return ""
	}
	p.i++
	return t.text
}

func (p *parser) name() Name {
	parts := []string{p.ident()}
	if p.take(".") {
		parts = append(parts, p.ident())
	}
	n, err := p.d.Name(parts...)
	if err != nil {
		p.fail("%v", err)
	}
	return n
}

func (p *parser) names() []string {
	p.need("(")
	out := []string{p.ident()}
	for p.err == nil && p.take(",") {
		out = append(out, p.ident())
	}
	p.need(")")
	seen := map[string]bool{}
	for _, n := range out {
		if seen[n] {
			p.fail("repeated column %q", n)
		}
		seen[n] = true
	}
	return out
}

func (p *parser) literal() string {
	negative := p.take("-")
	t := p.peek()
	if t.kind == 'n' {
		p.i++
		if negative {
			return "-" + t.text
		}
		return t.text
	}
	if !negative && t.kind == 's' {
		p.i++
		return "'" + strings.ReplaceAll(t.text, "'", "''") + "'"
	}
	if !negative && (p.take("null") || p.take("true") || p.take("false")) {
		return t.text
	}
	p.fail("expected a literal, found %q", t.text)
	return ""
}

func (p *parser) typeName() string {
	first := p.ident()
	name := first
	if first == "character" {
		name = "char"
		if p.take("varying") {
			name = "varchar"
		}
	}
	if first == "double" && p.take("precision") {
		name = "double precision"
	}
	if p.d == Postgres {
		switch name {
		case "int", "int4":
			name = "integer"
		case "int8":
			name = "bigint"
		case "int2":
			name = "smallint"
		case "bool":
			name = "boolean"
		case "numeric", "decimal":
			name = "numeric"
		case "serial":
			name = "integer"
		case "bigserial":
			name = "bigint"
		case "float8":
			name = "double precision"
		case "float4":
			name = "real"
		case "timestamptz":
			name = "timestamp with time zone"
		}
	} else if p.d == MySQL {
		switch name {
		case "integer":
			name = "int"
		case "boolean", "bool":
			name = "tinyint(1)"
		case "numeric":
			name = "decimal"
		}
	}
	allowed := map[Dialect]string{
		Postgres: "|integer|smallint|bigint|boolean|text|varchar|char|numeric|real|double precision|timestamp|timestamp with time zone|date|time|bytea|uuid|json|jsonb|",
		MySQL:    "|int|smallint|bigint|tinyint|tinyint(1)|varchar|char|text|longtext|decimal|double|float|date|datetime|timestamp|time|blob|binary|varbinary|json|",
		SQLite:   "|integer|int|bigint|real|double|double precision|float|text|varchar|char|blob|numeric|decimal|boolean|date|datetime|any|",
	}
	if !strings.Contains(allowed[p.d], "|"+name+"|") {
		p.fail("unsupported %s column type %q", p.d, first)
	}
	if p.take("(") {
		parts := []string{}
		for {
			t := p.peek()
			if t.kind != 'n' || strings.Contains(t.text, ".") {
				p.fail("expected integer type modifier")
				break
			}
			parts = append(parts, t.text)
			p.i++
			if !p.take(",") {
				break
			}
		}
		p.need(")")
		mods := "|char|varchar|numeric|decimal|timestamp|datetime|time|binary|varbinary|tinyint|"
		if !strings.Contains(mods, "|"+name+"|") || len(parts) > 1 && name != "numeric" && name != "decimal" {
			p.fail("unsupported type modifiers for %s", name)
		}
		name += "(" + strings.Join(parts, ",") + ")"
	}
	if p.d == Postgres && first == "timestamp" {
		if p.take("with") {
			p.need("time")
			p.need("zone")
			name += " with time zone"
		} else if p.take("without") {
			p.need("time")
			p.need("zone")
		}
	}
	if p.d == MySQL && p.take("unsigned") {
		name += " unsigned"
	}
	return name
}

func (p *parser) defaultValueFor(columnType string) string {
	if p.take("current_timestamp") {
		if p.take("(") {
			p.need(")")
		}
		return "CURRENT_TIMESTAMP"
	}
	if p.take("current_date") {
		return "CURRENT_DATE"
	}
	if p.take("(") {
		v := p.defaultValueFor(columnType)
		p.need(")")
		return v
	}
	v := p.literal()
	if p.take("::") {
		if p.d != Postgres {
			p.fail("literal casts are only supported in PostgreSQL")
		}
		castType := p.typeName()
		base := func(t string) string {
			if i := strings.IndexByte(t, '('); i >= 0 {
				return t[:i]
			}
			return t
		}
		if base(castType) != base(columnType) {
			p.fail("default cast to %s differs from column type %s", castType, columnType)
		}
	}
	if v == "null" {
		return ""
	}
	return v
}

func (p *parser) column() (Column, []Constraint) {
	c := Column{Name: p.ident()}
	serial := p.peek().text
	c.Type = p.typeName()
	if p.d == Postgres && (serial == "serial" || serial == "bigserial") {
		c.Identity = "serial"
		c.NotNull = true
	}
	var keys []Constraint
	seenDefault := false
	for p.err == nil {
		switch {
		case p.take("not"):
			p.need("null")
			c.NotNull = true
		case p.take("null"):
			c.NotNull = false
		case p.take("default"):
			if seenDefault {
				p.fail("column %s has repeated defaults", c.Name)
			}
			seenDefault = true
			c.Default = p.defaultValueFor(c.Type)
		case p.d == MySQL && p.take("auto_increment"):
			c.Identity = "auto_increment"
		case p.d == SQLite && p.take("autoincrement"):
			c.Identity = "autoincrement"
		case p.d == Postgres && p.take("generated"):
			mode := "always"
			if !p.take("always") {
				p.need("by")
				p.need("default")
				mode = "by default"
			}
			p.need("as")
			p.need("identity")
			c.Identity = mode
		default:
			switch p.peek().text {
			case "constraint", "primary", "unique", "check", "references":
				key := p.constraint(c.Name)
				if p.d == SQLite && key.Kind == "PRIMARY KEY" && p.take("autoincrement") {
					c.Identity = "autoincrement"
				}
				keys = append(keys, key)
				continue
			}
			return c, keys
		}
	}
	return c, keys
}

func (p *parser) constraint(column string) Constraint {
	var c Constraint
	if p.take("constraint") {
		c.Name = p.ident()
	}
	if column != "" {
		c.Columns = []string{column}
	}
	switch {
	case p.take("primary"):
		p.need("key")
		c.Kind = "PRIMARY KEY"
	case p.take("unique"):
		c.Kind = "UNIQUE"
		if p.d == MySQL {
			p.take("key")
			if c.Name == "" && column == "" && p.peek().text != "(" {
				c.Name = p.ident()
			}
		}
	case p.take("check"):
		c.Kind = "CHECK"
		c.Columns = nil
		p.need("(")
		c.Check = p.checkExpression(&c.Columns)
		p.need(")")
	case p.take("foreign"):
		p.need("key")
		c.Kind = "FOREIGN KEY"
	case column != "" && p.peek().text == "references":
		c.Kind = "FOREIGN KEY"
	default:
		p.fail("unsupported constraint %q", p.peek().text)
		return c
	}
	if c.Kind != "CHECK" && column == "" {
		c.Columns = p.names()
	}
	if c.Kind == "FOREIGN KEY" {
		p.need("references")
		c.Ref = p.name()
		c.RefCols = p.names()
		for p.take("on") && p.err == nil {
			var target *string
			if p.take("delete") {
				target = &c.Delete
			} else {
				p.need("update")
				target = &c.Update
			}
			switch {
			case p.take("no"):
				p.need("action")
				*target = ""
			case p.take("restrict"):
				*target = "RESTRICT"
			case p.take("cascade"):
				*target = "CASCADE"
			case p.take("set"):
				*target = "SET NULL"
				if p.take("default") {
					*target = "SET DEFAULT"
				} else {
					p.need("null")
				}
			default:
				p.fail("unsupported foreign key action")
			}
		}
	}
	return c
}

// Supported checks are boolean combinations of column-to-literal predicates.
func (p *parser) checkExpression(columns *[]string) string {
	var expr strings.Builder
	for {
		if p.take("(") {
			expr.WriteString("(" + p.checkExpression(columns) + ")")
			p.need(")")
		} else {
			col := p.ident()
			if !slices.Contains(*columns, col) {
				*columns = append(*columns, col)
			}
			expr.WriteString(p.d.Quote(col))
			if p.take("is") {
				expr.WriteString(" IS ")
				if p.take("not") {
					expr.WriteString("NOT ")
				}
				p.need("null")
				expr.WriteString("NULL")
			} else {
				op := p.peek().text
				if !slices.Contains([]string{"=", "<>", "!=", ">", "<", ">=", "<="}, op) {
					p.fail("unsupported check predicate")
					return expr.String()
				}
				p.i++
				expr.WriteString(" " + op + " " + p.literal())
			}
		}
		if p.err != nil {
			break
		}
		if p.take("and") {
			expr.WriteString(" AND ")
		} else if p.take("or") {
			expr.WriteString(" OR ")
		} else {
			break
		}
	}
	return expr.String()
}

func addConstraint(d Dialect, t *Table, c Constraint) error {
	for _, col := range c.Columns {
		if t.col(col) < 0 {
			return fmt.Errorf("constraint references missing column %s.%s", t.Name, col)
		}
	}
	if c.Kind == "PRIMARY KEY" && len(t.primary()) > 0 {
		return fmt.Errorf("table %s already has a primary key", t.Name)
	}
	if c.Name == "" {
		switch c.Kind {
		case "PRIMARY KEY":
			if d == Postgres {
				c.Name = t.Name.Table + "_pkey"
			}
		case "UNIQUE":
			if d == Postgres {
				c.Name = t.Name.Table + "_" + strings.Join(c.Columns, "_") + "_key"
			} else if d == MySQL {
				c.Name = c.Columns[0]
			}
		case "FOREIGN KEY", "CHECK":
			if d != SQLite {
				return fmt.Errorf("name the %s constraint on %s explicitly", c.Kind, t.Name)
			}
		}
	}
	for _, key := range t.Constraints {
		if c.Name != "" && c.Name == key.Name {
			return fmt.Errorf("duplicate constraint %s on %s", c.Name, t.Name)
		}
	}
	if c.Kind == "PRIMARY KEY" && d != SQLite {
		for _, col := range c.Columns {
			t.Columns[t.col(col)].NotNull = true
		}
	}
	t.Constraints = append(t.Constraints, c)
	return nil
}
