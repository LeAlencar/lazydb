package queryeditor

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	errFormatSyntax = errors.New("Cannot safely format this syntax. The draft is unchanged.")
	errFormatDraft  = errors.New("Enter one SELECT, INSERT, UPDATE or DELETE statement to format.")
	// Keep words in bind names and SQL Server temp tables out of the
	// clause checks, even when their spelling matches a keyword.
	namedBind = regexp.MustCompile(`^(?::|@@?|##?)[\pL\pN_$]+`)
	// SQLite treats a Tcl-style parameter's parenthesized suffix as part
	// of its name, even when the suffix contains commas or punctuation.
	sqliteBind = regexp.MustCompile(`^[:@$](?:[a-zA-Z0-9_$]|[^\x00-\x7f]|::)+(?:\([^\s)]*\))?`)
)

// formatToken shares F6's dialect boundaries, including comments and quoted
// blocks. Only an unquoted word can start a clause. Punctuation and opaque
// spans are copied from the source, never from the uppercased keyword.
func formatToken(s, driver string) (raw, word string, err error) {
	if driver == "cockroachdb" {
		driver = "postgres" // Same quoting and parameter syntax.
	}
	mysql := driver == "mysql" || driver == "mariadb"
	if s[0] == '$' && driver != "postgres" && dollarTag.MatchString(s) {
		return "", "", errFormatSyntax
	}
	if driver == "sqlite" && strings.ContainsRune(":@$", rune(s[0])) {
		if bind := sqliteBind.FindString(s); bind != "" {
			if strings.HasPrefix(s[len(bind):], "(") {
				return "", "", errFormatSyntax
			}
			return bind, "*", nil
		}
	}
	if driver == "oracle" && s[0] == ':' || mysql && s[0] == '@' ||
		driver == "sqlserver" && (s[0] == '@' || s[0] == '#') {
		if bind := namedBind.FindString(s); bind != "" {
			return bind, "*", nil
		}
	}
	n, word, err := statementToken(s, driver)
	if err != nil {
		return "", "", errors.New("Close quoted text and block comments before formatting.")
	}
	raw = s[:n]
	switch {
	case word == "" && strings.HasSuffix(raw, "\r") && strings.HasPrefix(s[n:], "\n"):
		// F6 stops at the first line terminator. Keep both bytes of CRLF.
		raw = s[:n+1]
	case strings.HasPrefix(raw, "/*"):
		// Executable comments can contain part of the surrounding statement.
		if mysql && (strings.HasPrefix(raw, "/*!") || strings.EqualFold(raw[:4], "/*M!")) {
			return "", "", errFormatSyntax
		}
		if driver != "postgres" && driver != "sqlserver" && strings.Contains(raw[2:], "/*") {
			return "", "", errFormatSyntax
		}
	case strings.HasPrefix(s, "*/"), raw == "\\", raw == "{", raw == "}", raw == "`", raw == "[", raw == "]":
		return "", "", errFormatSyntax
	case raw == "$" && driver == "postgres" && (len(s) < 2 || s[1] < '0' || s[1] > '9'):
		return "", "", errFormatSyntax
	case raw[0] >= utf8.RuneSelf && word == "*" && driver == "postgres":
		// PostgreSQL allows extra non-ASCII characters in identifiers.
		// An adjacent dollar tag could actually be part of the same name.
		return "", "", errFormatSyntax
	case (word == "Q" || word == "NQ") && strings.HasPrefix(s[n:], "'"):
		return "", "", errFormatSyntax
	case mysql && (raw[0] == '\'' || raw[0] == '"') && strings.Contains(raw, "\\"+raw[:1]):
		// NO_BACKSLASH_ESCAPES and ANSI_QUOTES can change where the quote ends.
		return "", "", errFormatSyntax
	case driver == "postgres" && raw[0] == '\'' && strings.Contains(raw, "\\'"):
		// Escape strings with an explicit E prefix are unambiguous.
		return "", "", errFormatSyntax
	}
	if raw == "," || raw == "(" || raw == ")" || raw == ";" {
		word = raw
	}
	return raw, word, nil
}

func clauseStart(word, prev, rest string) bool {
	switch word {
	case "FROM":
		return prev != "DELETE"
	case "WHERE", "HAVING", "GROUP", "ORDER", "LIMIT", "OFFSET", "FETCH",
		"UNION", "INTERSECT", "EXCEPT", "RETURNING", "VALUES", "SET", "SELECT":
		return true
	case "LEFT", "RIGHT", "INNER", "CROSS", "FULL", "NATURAL", "JOIN":
		if strings.HasPrefix(rest, "(") { // LEFT() and RIGHT() functions
			return false
		}
		switch prev {
		case "LEFT", "RIGHT", "INNER", "OUTER", "CROSS", "FULL", "NATURAL":
			return false
		}
		return true
	}
	return false
}

// Recognize a single top-level statement, including a CTE prefix, INSERT
// ... SELECT, set operations and FOR UPDATE. In particular, T-SQL batches
// don't always have semicolons between statements.
type formatStatement struct {
	verb, prev string
	depth      int
	ended      bool
}

func (s *formatStatement) advance(word string) error {
	if word == "" {
		return nil // comment
	}
	if s.ended {
		return errFormatDraft
	}
	if s.verb == "" {
		switch word {
		case "SELECT", "INSERT", "UPDATE", "DELETE", "WITH":
			s.verb, s.prev = word, word
			return nil
		default:
			return errFormatDraft
		}
	}
	switch word {
	case "(":
		s.depth++
	case ")":
		s.depth--
		if s.depth < 0 {
			return errFormatSyntax
		}
	case ";":
		if s.depth != 0 {
			return errFormatSyntax
		}
		s.ended = true
		return nil
	case "GO", "DELIMITER", "BEGIN", "DECLARE", "PROCEDURE", "FUNCTION", "CREATE", "DROP", "ALTER", "EXEC", "EXECUTE":
		return errFormatSyntax
	case "SELECT", "INSERT", "UPDATE", "DELETE":
		if s.depth == 0 {
			switch {
			case s.verb == "WITH", word == "SELECT" && s.verb == "INSERT":
				s.verb = word
			case word == "SELECT" && (s.prev == "UNION" || s.prev == "ALL" || s.prev == "INTERSECT" || s.prev == "EXCEPT"):
			case word == "UPDATE" && (s.prev == "FOR" || s.prev == "DO" || s.prev == "KEY"):
			default:
				return errFormatDraft
			}
		}
	}
	s.prev = word
	return nil
}

// formatSQL changes gaps only. Never separate adjacent lexemes (prefixes,
// operators, binds, numeric exponents, etc.) except after a list comma.
// Keep existing line breaks, including PostgreSQL string continuations.
// This checks lexical boundaries and statement shape, not SQL validity.
func formatSQL(sql, driver string) (string, error) {
	switch driver {
	case "postgres", "cockroachdb", "sqlite", "mysql", "mariadb", "sqlserver", "oracle", "clickhouse":
	default:
		return "", errors.New("Connect to a supported database before formatting.")
	}
	if !utf8.ValidString(sql) || strings.ContainsAny(sql, "\x00\x1b") || strings.Contains(strings.ReplaceAll(sql, "\r\n", ""), "\r") {
		return "", errFormatSyntax
	}
	var out strings.Builder
	var stmt formatStatement
	var lineStart, comma bool
	for sql != "" {
		rest := strings.TrimLeft(sql, " \t\r\n")
		gap := sql[:len(sql)-len(rest)]
		if rest == "" {
			break
		}
		raw, word, err := formatToken(rest, driver)
		if err != nil {
			return "", err
		}
		sql = rest[len(raw):]
		prev := stmt.prev
		if err := stmt.advance(word); err != nil {
			return "", err
		}
		switch {
		case out.Len() == 0:
		case lineStart || strings.Contains(gap, "\n"):
			out.WriteString(gap)
		case gap == "" && !comma:
		case stmt.depth == 0 && clauseStart(word, prev, sql):
			out.WriteByte('\n')
		default:
			out.WriteByte(' ')
		}
		out.WriteString(raw)
		lineStart = strings.HasSuffix(raw, "\n")
		comma = word == ","
	}
	if stmt.depth != 0 {
		return "", errFormatSyntax
	}
	if stmt.verb == "" || stmt.verb == "WITH" || stmt.prev == stmt.verb {
		return "", errFormatDraft
	}
	switch stmt.prev {
	case ",", "FROM", "WHERE", "JOIN", "SET", "BY", "HAVING", "UNION", "INTERSECT", "EXCEPT":
		return "", errFormatDraft
	}
	return out.String(), nil
}
