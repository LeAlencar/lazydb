package completion

import (
	"strings"
	"unicode"
)

type token struct {
	raw, name string
	ident     bool
}

func (t token) keyword() string {
	if !t.ident || t.raw != t.name {
		return ""
	}
	return strings.ToUpper(t.raw)
}

func word(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '_' || r == '$'
}

type fragment struct {
	tokens []token
	// Positions are rune offsets, matching the textarea's logical column.
	start, end, before int
	prefix             string
}

// scan considers the statement on both sides of the caret so SELECT o.<caret>
// can resolve an alias declared later in FROM. Nothing here executes SQL.
func scan(sql string, caret int, driver string) (fragment, bool) {
	r := []rune(sql)
	mysql := driver == "mysql" || driver == "mariadb"
	f := fragment{start: caret, end: caret}
	if caret < 0 || caret > len(r) {
		return f, false
	}
	for i := 0; i < len(r); {
		start, ch := i, r[i]
		i++
		identifier, skip, quoted, closed := false, false, false, true
		switch {
		case unicode.IsSpace(ch):
			continue
		case ch == ';':
			if start >= caret {
				return f, true
			}
			f.tokens, f.before = nil, 0
			continue
		case ch == '-' && i < len(r) && r[i] == '-' || ch == '#' && mysql:
			for i < len(r) && r[i] != '\n' && r[i] != '\r' {
				i++
			}
			skip, closed = true, false
		case ch == '/' && i < len(r) && r[i] == '*':
			i++
			depth := 1
			for i < len(r) && depth > 0 {
				switch {
				case i+1 < len(r) && r[i] == '/' && r[i+1] == '*':
					depth++
					i += 2
				case i+1 < len(r) && r[i] == '*' && r[i+1] == '/':
					depth--
					i += 2
				default:
					i++
				}
			}
			skip, closed = true, depth == 0
		case ch == '\'' || ch == '"' || ch == '\x60' || ch == '[':
			end := ch
			if ch == '[' {
				end = ']'
			}
			identifier, quoted, closed = ch != '\'', true, false
			escapes := driver == "clickhouse" || mysql && ch != '`' ||
				ch == '\'' && start > 0 && (r[start-1] == 'E' || r[start-1] == 'e') && (start == 1 || !word(r[start-2]))
			for i < len(r) {
				i++
				if escapes && r[i-1] == '\\' && i < len(r) {
					i++
					continue
				}
				if r[i-1] == end {
					if i < len(r) && r[i] == end {
						i++
						continue
					}
					closed = true
					break
				}
			}
		case ch == '$':
			for i < len(r) && word(r[i]) && r[i] != '$' {
				i++
			}
			if i < len(r) && r[i] == '$' {
				i++
				tag := string(r[start:i])
				rest := string(r[i:])
				body, _, found := strings.Cut(rest, tag)
				closed, quoted = found, true
				i += len([]rune(body))
				if found {
					i += len([]rune(tag))
				}
			}
		case word(ch):
			identifier = !unicode.IsNumber(ch)
			for i < len(r) && word(r[i]) {
				i++
			}
			// Oracle alternative quotes can contain bare apostrophes.
			if driver == "oracle" && i+1 < len(r) && r[i] == '\'' &&
				(strings.EqualFold(string(r[start:i]), "q") || strings.EqualFold(string(r[start:i]), "nq")) {
				end := r[i+1]
				if n := strings.IndexRune("[({<", end); n >= 0 {
					end = rune("])}>"[n])
				}
				i += 2
				identifier, quoted, closed = false, true, false
				for i < len(r) {
					i++
					if r[i-1] == end && i < len(r) && r[i] == '\'' {
						i++
						closed = true
						break
					}
				}
			}
		}
		if (skip || quoted && !identifier) && start < caret && (caret < i || !closed && caret == i) {
			return f, false
		}
		if skip {
			continue
		}
		if quoted && identifier && !closed && start < caret && caret < i {
			// Keep a following FROM visible while typing the closing quote.
			i = caret
		}
		raw := string(r[start:i])
		name := raw
		if quoted && identifier {
			end := i
			if closed {
				end--
			}
			delim := string(ch)
			if ch == '[' {
				delim = "]"
			}
			unescape := func(s string) string {
				if driver == "clickhouse" {
					s = strings.NewReplacer("\\\\", "\\", "\\"+delim, delim).Replace(s)
				}
				return strings.ReplaceAll(s, delim+delim, delim)
			}
			name = unescape(string(r[start+1 : end]))
			if start < caret && caret <= i {
				f.prefix = unescape(string(r[start+1 : min(end, caret)]))
			}
		}
		if identifier && start < caret && caret <= i {
			f.start, f.end = start, i
			if !quoted {
				f.prefix = string(r[start:caret])
			}
		}
		f.tokens = append(f.tokens, token{raw, name, identifier})
		if i <= f.start {
			f.before = len(f.tokens)
		}
	}
	return f, true
}
