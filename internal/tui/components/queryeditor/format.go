package queryeditor

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	errFormatSyntax = errors.New("Cannot safely format this syntax. The draft is unchanged.")
	errFormatDraft  = errors.New("Enter one complete SELECT, INSERT, UPDATE or DELETE statement to format.")
	// Keep words in bind names and SQL Server temp tables out of the
	// clause checks, even when their spelling matches a keyword.
	namedBind = regexp.MustCompile(`^(?::|@@?|##?)[\pL\pN_$]+`)
	// SQLite treats a Tcl-style parameter's parenthesized suffix as part
	// of its name, even when the suffix contains commas or punctuation.
	sqliteBind     = regexp.MustCompile(`^[:@$](?:[a-zA-Z0-9_$]|[^\x00-\x7f]|::)+(?:\([^\s)]*\))?`)
	duckBind       = regexp.MustCompile(`^\$[\pL_][\pL\pN_]*`)
	clickHouseBind = regexp.MustCompile(`^\{[a-zA-Z_][a-zA-Z0-9_]*:[a-zA-Z][a-zA-Z0-9_]*\}`)
)

// formatToken shares F6's dialect boundaries, including comments and quoted
// blocks. Only an unquoted word can start a clause. Punctuation and opaque
// spans are copied from the source, never from the uppercased keyword.
func formatToken(s, driver string) (raw, word string, err error) {
	if driver == "clickhouse" {
		if bind := clickHouseBind.FindString(s); bind != "" {
			return bind, "*", nil
		}
		if s[0] == '#' || s[0] == '$' {
			return "", "", errFormatSyntax
		}
	}
	if driver == "duckdb" && s[0] == '$' && !dollarTag.MatchString(s) {
		if bind := duckBind.FindString(s); bind != "" {
			return bind, "*", nil
		}
	}
	if driver == "cockroachdb" || driver == "duckdb" {
		driver = "postgres" // Share dollar quotes and escape strings.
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
	switch raw {
	case ",", "(", ")", ";", "=", "+", "-", "/", "<", ">":
		word = raw
	}
	return raw, word, nil
}

func clauseStart(word, prev, rest string) bool {
	switch word {
	case "FROM":
		return prev != "DELETE" && prev != "DISTINCT"
	case "WHERE", "HAVING", "GROUP", "ORDER", "LIMIT", "OFFSET", "FETCH",
		"UNION", "INTERSECT", "EXCEPT", "RETURNING", "VALUES", "SET", "SELECT", "WINDOW", "QUALIFY":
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

// A parenthesized query or window owns its clauses. Ordinary expressions
// (including EXTRACT(... FROM ...) and function argument lists) stay inline.
type formatFrame struct {
	open, last           int
	verb, prev           string
	window, namedWindows bool
	cte                  bool
}

func (f formatFrame) block() bool { return f.verb != "" || f.window && f.prev != "" }

func (f formatFrame) complete() bool {
	switch f.prev {
	case ",", "=", "+", "-", "/", "<", ">":
		return false
	}
	if f.verb == "WITH" || f.cte && f.verb == "" {
		return false
	}
	if f.verb == "" && !f.window {
		return true
	}
	switch f.prev {
	case "SELECT", "INSERT", "DELETE", "FROM", "WHERE", "JOIN", "SET", "BY",
		"HAVING", "UNION", "INTERSECT", "EXCEPT", "ORDER", "GROUP", "PARTITION",
		"WINDOW", "OVER", "AS", "AND", "OR", "ON", "RETURNING", "LIMIT", "QUALIFY", "VALUES", "INTO":
		return false
	}
	return f.prev != "UPDATE" || f.verb == "SELECT" // FOR UPDATE
}

// advance classifies a token within its own parentheses. Only recognize a
// second verb for CTEs, INSERT ... SELECT, set operations and update clauses.
func (f *formatFrame) advance(word string, pos int, root bool) error {
	if f.namedWindows && (word == "ORDER" || word == "LIMIT" || word == "QUALIFY") {
		f.namedWindows = false
	}
	switch word {
	case "GO", "DELIMITER", "BEGIN", "DECLARE", "PROCEDURE", "FUNCTION", "CREATE", "DROP", "ALTER", "EXEC", "EXECUTE":
		return errFormatSyntax
	case "SELECT", "INSERT", "UPDATE", "DELETE":
		switch {
		case f.prev == "" && !f.window, f.verb == "WITH" && f.prev == ")", word == "SELECT" && f.verb == "INSERT":
			f.verb = word
		case word == "SELECT" && (f.prev == "UNION" || f.prev == "ALL" || f.prev == "INTERSECT" || f.prev == "EXCEPT"):
		case word == "UPDATE" && (f.prev == "FOR" || f.prev == "DO" || f.prev == "KEY"):
		default:
			return errFormatDraft
		}
	case "WITH":
		if f.prev == "" {
			f.verb = word
		}
	case "VALUES":
		if !root && f.prev == "" {
			f.verb = word
		}
	case "WINDOW":
		f.namedWindows = true
	case "FROM", "WHERE", "HAVING", "GROUP", "ORDER", "UNION", "INTERSECT", "EXCEPT", ",":
		switch f.prev {
		case "SELECT", ",", "BY", "WHERE", "FROM", "HAVING", "AS", "ON", "=":
			return errFormatDraft
		}
		if word == "," && f.prev == "" {
			return errFormatDraft
		}
	}
	if root && f.verb == "" {
		return errFormatDraft
	}
	if f.window && (f.prev == "PARTITION" || f.prev == "ORDER") && word != "BY" {
		return errFormatDraft
	}
	f.prev, f.last = word, pos
	return nil
}

func (f formatFrame) newline(word, rest string) bool {
	if f.window {
		switch word {
		case "PARTITION", "ORDER", "ROWS", "RANGE", "GROUPS":
			return true
		}
	}
	if f.verb == "" {
		return false
	}
	if f.prev == "," && (f.verb == "WITH" || f.namedWindows) {
		return true
	}
	return clauseStart(word, f.prev, rest)
}

func formatError(sql string, pos int, err error) error {
	prefix := sql[:pos]
	return fmt.Errorf("Line %d, column %d. %w", 1+strings.Count(prefix, "\n"),
		1+utf8.RuneCountInString(prefix[strings.LastIndexByte(prefix, '\n')+1:]), err)
}

func formatSQL(sql, driver string) (string, error) {
	out, _, err := formatRange(sql, driver, 0, len(sql), 0)
	return out, err
}

// Change only gaps. In addition to list commas, parentheses around complete
// queries and windows are safe places to insert a break even without a gap.
// Offsets refer to the original draft, including text outside the edit.
func formatRange(sql, driver string, start, end, caret int) (string, int, error) {
	switch driver {
	case "postgres", "cockroachdb", "sqlite", "mysql", "mariadb", "sqlserver", "oracle", "clickhouse", "duckdb":
	default:
		return "", 0, errors.New("Connect to a supported database before formatting.")
	}
	src := sql[start:end]
	if !utf8.ValidString(src) || strings.ContainsAny(src, "\x00\x1b") || strings.Contains(strings.ReplaceAll(src, "\r\n", ""), "\r") {
		return "", 0, errFormatSyntax
	}

	var out strings.Builder
	frames := []formatFrame{{last: start}}
	indent, mapped := 0, caret
	var lineStart, comma, ended bool
	for i := start; i < end; {
		rest := strings.TrimLeft(sql[i:end], " \t\r\n")
		if rest == "" {
			break
		}
		pos := end - len(rest)
		gap := sql[i:pos]
		raw, word, err := formatToken(rest, driver)
		if err != nil {
			return "", 0, formatError(sql, pos, err)
		}
		i = pos + len(raw)
		f := &frames[len(frames)-1]
		root := len(frames) == 1
		lineBreak := false
		switch {
		case word == "":
			// Keep comments in place without changing clause state.
		case ended:
			return "", 0, formatError(sql, pos, errFormatDraft)
		case word == ";":
			if !root {
				return "", 0, formatError(sql, f.open, errFormatSyntax)
			}
			ended = true
		case word == ")":
			if root || !f.complete() {
				return "", 0, formatError(sql, pos, errFormatSyntax)
			}
			if f.block() {
				indent--
				lineBreak = true
			}
			frames = frames[:len(frames)-1]
			parent := &frames[len(frames)-1]
			parent.prev, parent.last = ")", pos
		default:
			prev := f.prev
			lineBreak = f.newline(word, sql[i:end]) && (gap != "" || comma || lineStart)
			if err := f.advance(word, pos, root); err != nil {
				return "", 0, formatError(sql, pos, err)
			}
			if !root && prev == "" && f.block() {
				indent++
				lineBreak = true
			}
			if word == "(" {
				if len(frames) > 64 {
					return "", 0, formatError(sql, pos, errFormatSyntax)
				}
				window := prev == "OVER" || f.namedWindows && prev == "AS"
				cte := f.verb == "WITH" && (prev == "AS" || prev == "MATERIALIZED")
				frames = append(frames, formatFrame{open: pos, window: window, cte: cte})
			}
		}

		switch {
		case out.Len() == 0:
		case lineBreak:
			if n := strings.LastIndexByte(gap, '\n'); n >= 0 {
				out.WriteString(gap[:n+1])
			} else if !lineStart {
				out.WriteByte('\n')
			}
			out.WriteString(strings.Repeat("  ", indent))
		case lineStart || strings.Contains(gap, "\n"):
			out.WriteString(gap)
		case gap != "" || comma:
			out.WriteByte(' ')
		}
		// Keep the caret at its offset in the same raw token. In a
		// shortened whitespace gap, stop at the next token's start.
		if caret >= pos {
			mapped = start + out.Len() + caret - pos
		} else if caret >= start {
			mapped = min(mapped, start+out.Len())
		}
		out.WriteString(raw)
		lineStart = strings.HasSuffix(raw, "\n")
		comma = word == ","
	}
	if len(frames) != 1 {
		return "", 0, formatError(sql, frames[len(frames)-1].open, errFormatSyntax)
	}
	if frames[0].verb == "" || !frames[0].complete() {
		return "", 0, formatError(sql, frames[0].last, errFormatDraft)
	}
	return out.String(), mapped, nil
}
