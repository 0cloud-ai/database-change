package model

import (
	"fmt"
	"strings"
)

type token struct {
	text string
	kind byte
}

type Statement struct {
	SQL    string
	Line   int
	tokens []token
}

// IsDDL classifies the statement root. Apply validates the full operation.
func (s Statement) IsDDL() bool {
	if len(s.tokens) == 0 || s.tokens[0].kind != 'w' {
		return false
	}
	switch s.tokens[0].text {
	case "create", "alter", "drop":
		return true
	default:
		return false
	}
}

// Parse lexes scripts into statements without splitting literals or comments.
func Parse(dialect Dialect, sql string) ([]Statement, error) {
	var result []Statement
	var tokens []token
	start := 0
	emit := func(end int) {
		if len(tokens) != 0 {
			result = append(result, Statement{sql[start:end], 1 + strings.Count(sql[:start], "\n"), tokens})
			tokens = nil
		}
	}
	for i := 0; i < len(sql); {
		c := sql[i]
		if strings.ContainsRune(" \r\n\t\f\v", rune(c)) {
			i++
			continue
		}
		rest := sql[i:]
		if strings.HasPrefix(rest, "--") || dialect == MySQL && c == '#' {
			if dialect == MySQL && strings.HasPrefix(rest, "--") && len(rest) > 2 && !strings.ContainsRune(" \t\r\n", rune(rest[2])) {
				return nil, lexError(sql, i, "MySQL line comments require whitespace after --")
			}
			n := strings.IndexByte(rest, '\n')
			if n < 0 {
				break
			}
			i += n
			continue
		}
		if strings.HasPrefix(rest, "/*") {
			if strings.HasPrefix(rest, "/*!") || strings.HasPrefix(rest, "/*+") || strings.HasPrefix(rest, "/*M!") {
				return nil, lexError(sql, i, "executable comments and hints are unsupported")
			}
			depth := 1
			at := i
			i += 2
			for i < len(sql) && depth != 0 {
				if strings.HasPrefix(sql[i:], "/*") {
					if dialect != Postgres {
						return nil, lexError(sql, i, "nested comments are only supported by PostgreSQL")
					}
					depth++
					i += 2
				} else if strings.HasPrefix(sql[i:], "*/") {
					depth--
					i += 2
				} else {
					i++
				}
			}
			if depth != 0 {
				return nil, lexError(sql, at, "unfinished comment")
			}
			continue
		}
		if c == ';' {
			emit(i)
			i++
			continue
		}
		if len(tokens) == 0 {
			start = i
		}
		at := i
		switch {
		case c == '\'' || c == '"' && dialect != MySQL || c == 96 && dialect != Postgres:
			var value strings.Builder
			i++
			closed := false
			for i < len(sql) {
				if sql[i] == '\\' || sql[i] == 0 {
					return nil, lexError(sql, i, "backslashes and NUL in quoted tokens are unsupported")
				}
				if sql[i] == c {
					i++
					if i == len(sql) || sql[i] != c {
						closed = true
						break
					}
				}
				value.WriteByte(sql[i])
				i++
			}
			if !closed {
				return nil, lexError(sql, at, "unfinished quoted token")
			}
			kind := byte('i')
			if c == '\'' {
				kind = 's'
			}
			tokens = append(tokens, token{value.String(), kind})
		case letter(c):
			i++
			for i < len(sql) && (letter(sql[i]) || digit(sql[i])) {
				i++
			}
			tokens = append(tokens, token{strings.ToLower(sql[at:i]), 'w'})
		case digit(c):
			i++
			for i < len(sql) && digit(sql[i]) {
				i++
			}
			if i+1 < len(sql) && sql[i] == '.' && digit(sql[i+1]) {
				i++
				for i < len(sql) && digit(sql[i]) {
					i++
				}
			}
			tokens = append(tokens, token{sql[at:i], 'n'})
		case strings.ContainsRune("(),.+-*/%=<>!:", rune(c)):
			i++
			for _, op := range []string{"<=", ">=", "<>", "!=", "::"} {
				if strings.HasPrefix(rest, op) {
					i++
					break
				}
			}
			tokens = append(tokens, token{sql[at:i], 'p'})
		default:
			return nil, lexError(sql, i, fmt.Sprintf("unsupported character %q", c))
		}
	}
	emit(len(sql))
	return result, nil
}

func lexError(sql string, at int, message string) error {
	return fmt.Errorf("line %d: %s", 1+strings.Count(sql[:at], "\n"), message)
}

func letter(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func digit(c byte) bool { return c >= '0' && c <= '9' }
