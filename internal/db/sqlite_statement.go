package db

import (
	"errors"
	"strings"
)

// The SQLite driver accepts batches. Permit one statement, including a single
// trailing semicolon. File mode and query_only enforce read-only access even
// for WITH clauses whose final operation changes data.
func checkSQLiteStatement(statement string, readOnly bool) error {
	if strings.ContainsRune(statement, 0) {
		return errors.New("SQLite SQL cannot contain a NUL byte")
	}
	s := strings.TrimPrefix(statement, "\ufeff")
	started, ended := false, false
	for len(s) > 0 {
		switch {
		case strings.ContainsRune(" \t\n\r\f", rune(s[0])):
			s = s[1:]
			continue
		case strings.HasPrefix(s, "--"):
			_, s, _ = strings.Cut(s, "\n")
			continue
		case strings.HasPrefix(s, "/*"):
			end := strings.Index(s[2:], "*/")
			if end < 0 {
				return errors.New("unterminated SQLite comment")
			}
			s = s[4+end:]
			continue
		}
		if ended || (!started && s[0] == ';') {
			return errors.New("only one SQLite statement is allowed")
		}
		if !started {
			started = true
			if readOnly {
				i := 0
				for i < len(s) && (s[i] >= 'a' && s[i] <= 'z' || s[i] >= 'A' && s[i] <= 'Z') {
					i++
				}
				switch strings.ToUpper(s[:i]) {
				case "SELECT", "WITH", "VALUES", "EXPLAIN":
				default:
					return errors.New("SQLite read-only queries must start with SELECT, WITH, VALUES or EXPLAIN")
				}
			}
		}
		ch := s[0]
		s = s[1:]
		switch ch {
		case ';':
			ended = true
		case '\'', '"', '`', '[':
			if ch == '[' {
				ch = ']'
			}
			// A doubled quote closes one quoted span and opens another.
			end := strings.IndexByte(s, ch)
			if end < 0 {
				return errors.New("unterminated SQLite quote")
			}
			s = s[end+1:]
		}
	}
	if !started {
		return errors.New("expected a SQLite statement")
	}
	return nil
}
