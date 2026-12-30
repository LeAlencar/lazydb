package queryeditor

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

// HasTemplateMarker distinguishes a parameter attempt (even an invalid
// one) from literal braces in a string, comment or dialect-specific quote.
func HasTemplateMarker(sql, driver string) bool {
	if !strings.Contains(sql, "{{") {
		return false
	}
	for sql != "" {
		if strings.HasPrefix(sql, "{{") {
			return true
		}
		n, _, err := statementToken(sql, driver)
		if err != nil {
			return false
		}
		sql = sql[n:]
	}
	return false
}

// RunStatement uses the regular execution path so confirmation, cancellation
// and history see exactly the SQL selected for this run. Never swap the draft.
func (m *Model) RunStatement(driver string) tea.Cmd {
	if m.menu != nil {
		m.DismissCompletion()
		return nil
	}
	if m.loading || m.browsing {
		return nil
	}
	sql := m.SQL()
	if m.textarea.HasSelection() {
		_, lo, hi := m.selectionOffsets(sql)
		selected := sqlRange{lo, hi}.trim(sql)
		if selected.lo == selected.hi {
			m.notice = errNoStatement.Error()
			return nil
		}
		return m.run(sql, selected)
	}
	span, err := statementRangeAt(sql, m.caretByte(sql), driver)
	if err != nil {
		m.notice = err.Error()
		return nil
	}
	return m.run(sql, span)
}

// Logical textarea columns count runes, not terminal cells or encoded bytes.
func (m Model) caretByte(sql string) int {
	return positionByte(sql, m.textarea.Line(), m.textarea.Column())
}

func positionByte(sql string, line, column int) int {
	i := 0
	for range line {
		i += strings.IndexByte(sql[i:], '\n') + 1
	}
	for range column {
		_, size := utf8.DecodeRuneInString(sql[i:])
		i += size
	}
	return i
}

var (
	errNoStatement = errors.New("Move the cursor into a statement or select SQL to run.")
	errOpenQuote   = errors.New("Close the quoted text or block comment before running this statement.")
	errCompound    = errors.New("Select the complete SQL block to run it with F6.")
	statementWord  = regexp.MustCompile(`^[\pL_][\pL\pN_$]*`)
	dollarTag      = regexp.MustCompile(`^\$(?:[\pL_][\pL\pN_]*)?\$`)
)

// statementRangeAt finds a range in the original buffer, without reconstructing
// tokens. A delimiter belongs to the preceding statement, as does a caret
// just after it before whitespace. Stop as soon as the chosen statement ends
// so an unfinished draft below it is harmless.
func statementRangeAt(sql string, caret int, driver string) (sqlRange, error) {
	start, first, stop, err := statementBounds(sql, caret, driver)
	if err != nil {
		return sqlRange{}, err
	}
	if first < 0 || caret < first && strings.ContainsAny(sql[caret:first], "\r\n") {
		return sqlRange{}, errNoStatement
	}
	return sqlRange{start, min(stop+1, len(sql))}.trim(sql), nil
}

// Keep the original offsets even for repeated statements. The first token
// excludes leading comments. Stop is the terminator or the end of the draft.
func statementBounds(sql string, caret int, driver string) (start, first, stop int, err error) {
	if caret < 0 || caret > len(sql) {
		return 0, 0, 0, errNoStatement
	}
	end := len(strings.TrimRightFunc(sql, unicode.IsSpace))
	first = -1
	var verb string
	for i := 0; ; {
		s := sql[i:]
		if s == "" || s[0] == ';' {
			after := caret == i+1 && (len(s) <= 1 || s[1] <= ' ')
			if caret <= i || after || caret == len(sql) && i+1 == end {
				return start, first, i, nil
			}
			i++
			start, first, verb = i, -1, ""
			continue
		}
		n, token, err := statementToken(s, driver)
		if err != nil {
			return 0, 0, 0, err
		}
		if token != "" {
			if first < 0 {
				first, verb = i, token
			}
			if compoundSQL(driver, verb, token) {
				return 0, 0, 0, errCompound
			}
		}
		i += n
	}
}

// An internal delimiter can make part of a procedure look like a complete
// query. Ask for an explicit selection when we recognize a compound block.
func compoundSQL(driver, verb, token string) bool {
	switch verb {
	case "DELIMITER":
		return driver == "mysql" || driver == "mariadb"
	case "DECLARE":
		return driver == "oracle"
	case "BEGIN":
		return driver == "oracle" || driver == "sqlserver" && token != "BEGIN" && token != "TRAN" && token != "TRANSACTION"
	case "CREATE", "ALTER":
		switch token {
		case "TRIGGER", "PROCEDURE", "PROC", "PACKAGE", "FUNCTION":
			return driver != "postgres"
		case "ATOMIC":
			return driver == "postgres"
		}
	}
	return false
}

// statementToken consumes one lexeme. Whitespace and comments have no token.
// Driver-specific quotes keep embedded delimiters in the same statement.
func statementToken(s, driver string) (int, string, error) {
	pg := driver == "postgres" || driver == "cockroachdb"
	mysql := driver == "mysql" || driver == "mariadb"
	switch {
	case s[0] <= ' ':
		return 1, "", nil
	case mysql && s[0] == '#' || strings.HasPrefix(s, "--") && (!mysql || len(s) > 2 && s[2] <= ' '):
		if end := strings.IndexAny(s, "\r\n"); end >= 0 {
			return end + 1, "", nil
		}
		return len(s), "", nil
	case strings.HasPrefix(s, "/*"):
		depth := 1
		for i := 2; i < len(s); i++ {
			switch {
			case (pg || driver == "sqlserver") && strings.HasPrefix(s[i:], "/*"):
				depth++
				i++
			case strings.HasPrefix(s[i:], "*/"):
				depth--
				if depth == 0 {
					return i + 2, "", nil
				}
				i++
			}
		}
		return 0, "", errOpenQuote
	case pg && s[0] == '$':
		if tag := dollarTag.FindString(s); tag != "" {
			return quotedBlock(s, len(tag), tag)
		}
	}
	word := statementWord.FindString(s)
	upper := strings.ToUpper(word)
	escaped := pg && upper == "E" && strings.HasPrefix(s[len(word):], "'")
	if word != "" && !escaped {
		if driver == "oracle" && (upper == "Q" || upper == "NQ") && strings.HasPrefix(s[len(word):], "'") {
			delim, size := utf8.DecodeRuneInString(s[len(word)+1:])
			if i := strings.IndexRune("[({<", delim); i >= 0 {
				delim = rune("])}>"[i])
			}
			return quotedBlock(s, len(word)+1+size, string(delim)+"'")
		}
		return len(word), upper, nil
	}
	quote := s[len(word)]
	switch {
	case quote == '\'' || quote == '"':
		escaped = escaped || mysql || driver == "clickhouse"
	case quote == '[' && (driver == "sqlite" || driver == "sqlserver"):
		quote = ']'
	case quote == '`' && (driver == "sqlite" || mysql || driver == "clickhouse"):
		escaped = driver == "clickhouse"
	default:
		_, n := utf8.DecodeRuneInString(s)
		return n, "*", nil
	}
	for i := len(word) + 1; i < len(s); i++ {
		switch {
		case escaped && s[i] == '\\':
			i++
		case s[i] == quote:
			if (quote != ']' || driver != "sqlite") && i+1 < len(s) && s[i+1] == quote {
				i++
				continue
			}
			return i + 1, "*", nil
		}
	}
	return 0, "", errOpenQuote
}

func quotedBlock(s string, from int, close string) (int, string, error) {
	i := strings.Index(s[from:], close)
	if i < 0 {
		return 0, "", errOpenQuote
	}
	return from + i + len(close), "*", nil
}
