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
func scan(sql string, caret int) (fragment, bool) {
	r := []rune(sql)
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
		case ch == '-' && i < len(r) && r[i] == '-':
			for i < len(r) && r[i] != '\n' {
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
			for i < len(r) {
				i++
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
			identifier = true
			for i < len(r) && word(r[i]) {
				i++
			}
		}
		if (skip || quoted && !identifier) && start < caret && (caret < i || !closed && caret == i) {
			return f, false
		}
		if skip {
			continue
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
			name = strings.ReplaceAll(string(r[start+1:end]), delim+delim, delim)
		}
		if identifier && start < caret && caret <= i {
			f.start, f.end = start, i
			f.prefix = string(r[start:caret])
			if quoted {
				if !closed {
					// An unfinished identifier need not own the rest of the draft.
					f.end = caret
				}
				f.prefix = strings.TrimPrefix(f.prefix, string(ch))
				if closed && caret == i {
					f.prefix = name
				}
			}
		}
		f.tokens = append(f.tokens, token{raw, name, identifier})
		if i <= f.start {
			f.before = len(f.tokens)
		}
	}
	return f, true
}
