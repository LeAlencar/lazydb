package plan

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	errStatement = errors.New("expected one complete query to explain")
	errQuery     = errors.New("EXPLAIN supports SELECT or VALUES, optionally with a read-only WITH clause")
	errParameter = errors.New("replace query parameters with values before inspecting a plan")
	word         = regexp.MustCompile(`^[\pL_][\pL\pN_$]*`)
	dollarQuote  = regexp.MustCompile(`^\$(?:[\pL_][\pL\pN_]*)?\$`)
)

// IsQuery screens SQL for the same single, read-only query shape as EXPLAIN.
// This is a preflight check. Always use the driver's read-only execution path.
func IsQuery(src, driver string) bool {
	_, err := singleQuery(src, driver)
	return err == nil
}

// singleQuery admits a query, never caller-supplied EXPLAIN options. Check
// the entire input, including CTE bodies, before asking ReadQuery to plan it.
// Keep quoted content intact and strip only an optional final terminator.
func singleQuery(src, driver string) (string, error) {
	if !utf8.ValidString(src) || strings.ContainsRune(src, 0) {
		return "", errStatement
	}
	src = strings.TrimPrefix(src, "\ufeff")
	started, query, ended := false, false, false
	depth := 0
	var previous string
	for s := src; len(s) > 0; {
		token, rest, err := nextToken(s, driver == "postgres")
		if err != nil {
			return "", err
		}
		if token == "" {
			s = rest
			continue
		}
		if ended {
			return "", errStatement
		}
		if !started {
			if token != "SELECT" && token != "WITH" && token != "VALUES" {
				return "", errQuery
			}
			started = true
		}
		switch token {
		case "SELECT", "VALUES":
			if depth == 0 {
				query = true
			}
		case "INSERT", "UPDATE", "DELETE", "MERGE", "INTO":
			return "", errQuery
		case "SHARE":
			if previous == "FOR" || previous == "KEY" {
				return "", errQuery
			}
		case "(":
			depth++
		case ")":
			depth--
			if depth < 0 {
				return "", errStatement
			}
		case ";":
			src = src[:len(src)-len(s)]
			ended = true
		}
		previous, s = token, rest
	}
	if !query || depth != 0 {
		return "", errStatement
	}
	return src, nil
}

// nextToken returns an uppercase word or the leading delimiter of one SQL
// token. Only whitespace and comments return an empty token.
func nextToken(s string, pg bool) (string, string, error) {
	switch {
	case strings.ContainsRune(" \r\n\t\f", rune(s[0])):
		return "", s[1:], nil
	case strings.HasPrefix(s, "--"):
		eol := "\n"
		if pg {
			eol = "\r\n"
		}
		if i := strings.IndexAny(s, eol); i >= 0 {
			return "", s[i+1:], nil
		}
		return "", "", nil
	case strings.HasPrefix(s, "/*"):
		level := 1
		for i := 2; i < len(s); i++ {
			switch {
			case pg && strings.HasPrefix(s[i:], "/*"):
				level++
				i++
			case strings.HasPrefix(s[i:], "*/"):
				level--
				if level == 0 {
					return "", s[i+2:], nil
				}
				i++
			}
		}
		return "", "", errStatement
	case pg && s[0] == '$':
		tag := dollarQuote.FindString(s)
		if tag == "" {
			return "", "", errParameter
		}
		_, rest, ok := strings.Cut(s[len(tag):], tag)
		if !ok {
			return "", "", errStatement
		}
		return "$", rest, nil
	case !pg && strings.ContainsRune("?:@$#", rune(s[0])):
		// SQLite named parameters can include parenthesized text with
		// arbitrary quote characters. The editor has no bindings.
		return "", "", errParameter
	}

	escaped := pg && len(s) > 1 && (s[0] == 'E' || s[0] == 'e') && s[1] == '\''
	if escaped {
		s = s[1:]
	}
	if s[0] == '\'' || s[0] == '"' || !pg && (s[0] == '[' || s[0] == '`') {
		quote := s[0]
		if quote == '[' {
			quote = ']'
		}
		for i := 1; i < len(s); i++ {
			switch {
			case escaped && s[i] == '\\':
				i++
			case s[i] == quote:
				if quote != ']' && i+1 < len(s) && s[i+1] == quote {
					i++
					continue
				}
				return s[:1], s[i+1:], nil
			}
		}
		return "", "", errStatement
	}
	if token := word.FindString(s); token != "" {
		return strings.ToUpper(token), s[len(token):], nil
	}
	return s[:1], s[1:], nil
}
