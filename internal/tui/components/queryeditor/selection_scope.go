package queryeditor

import (
	"regexp"
	"strings"
	"unicode"
)

// Half-open byte offsets in the draft, independent of wraps and cell widths.
type sqlRange struct{ lo, hi int }

var (
	selectionNumber = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?`)
	selectionMarks  = regexp.MustCompile(`^\pM[\pL\pM\pN_$]*`)
)

func (r sqlRange) trim(sql string) sqlRange {
	r.lo = r.hi - len(strings.TrimLeftFunc(sql[r.lo:r.hi], unicode.IsSpace))
	r.hi = r.lo + len(strings.TrimRightFunc(sql[r.lo:r.hi], unicode.IsSpace))
	return r
}

// F6 only needs to find delimiters. Group the digits of a number and keep
// combining marks with their identifier when choosing a selection endpoint.
func selectionToken(s, driver string) (int, string, error) {
	n, word, err := statementToken(s, driver)
	if err != nil {
		return 0, "", err
	}
	switch {
	case word != "" && word != "*":
		if suffix := selectionMarks.FindString(s[n:]); suffix != "" {
			n += len(suffix)
			word = strings.ToUpper(s[:n])
		}
	case s[0] >= '0' && s[0] <= '9' || s[0] == '.':
		if number := selectionNumber.FindString(s); number != "" {
			n = len(number)
		}
	}
	return n, word, nil
}

// Each pair of parentheses owns its argument list or subquery. An unfinished
// list still has expressions, but only a real closing token creates a pair.
type selectionFrame struct {
	start, clause, body, item int
	name, call                int
	prev                      string
	query, between            bool
}

func newSelectionFrame(start, call int) selectionFrame {
	return selectionFrame{start: start, clause: start, body: start, item: start, name: -1, call: call}
}

// selectionRanges emits inner scopes as they close. Keep only strict parents
// of the last range, starting at the caret or the user's manual selection.
func selectionRanges(sql, driver string, initial sqlRange) []sqlRange {
	path := []sqlRange{initial}
	if driver == "duckdb" {
		driver = "postgres" // As in formatToken, recognize dollar quotes.
	}
	start, first, stop, err := statementBounds(sql, initial.lo, driver)
	if err != nil {
		return path
	}
	statement := sqlRange{start, min(stop+1, len(sql))}.trim(sql)
	if initial.lo < statement.lo || initial.hi > statement.hi {
		// With the caret in indentation or trailing whitespace, follow F6.
		// A manual selection must always fit entirely inside the next scope.
		if initial.lo == initial.hi && first >= 0 && (initial.lo >= first || !strings.ContainsAny(sql[initial.lo:first], "\r\n")) {
			return append(path, statement)
		}
		return path
	}
	add := func(lo, hi int) {
		last := path[len(path)-1]
		if lo > last.lo || hi < last.hi || lo >= hi {
			return
		}
		r := sqlRange{lo, hi}.trim(sql)
		if r.lo <= last.lo && r.hi >= last.hi && r != last {
			path = append(path, r)
		}
	}
	finish := func(f selectionFrame, pos int) {
		add(f.item, pos)
		add(f.body, pos)
		add(f.clause, pos)
	}
	frames := []selectionFrame{newSelectionFrame(start, -1)}
	for i := start; i < stop; {
		s := sql[i:stop]
		n, word, err := selectionToken(s, driver)
		if err != nil {
			return path[:1]
		}
		pos := i
		i += n
		raw := s[:n]
		f := &frames[len(frames)-1]
		switch {
		case word == "":
			if raw[0] > ' ' { // Opaque comment, excluding its line break.
				add(pos, i)
			}
			continue
		case raw == "(":
			if len(frames) > 64 {
				return path[:1]
			}
			call := -1
			if f.name >= 0 && pos > 0 && sql[pos-1] > ' ' {
				call = f.name
			}
			frames = append(frames, newSelectionFrame(i, call))
			continue
		case raw == ")" && len(frames) > 1:
			finish(*f, pos)
			add(f.start, pos)
			add(f.start-1, i)
			if f.call >= 0 {
				add(f.call, i)
			}
			frames = frames[:len(frames)-1]
			f = &frames[len(frames)-1]
			word = ")"
		case raw == "," || word == "OR" || word == "AND" && !f.between:
			add(f.item, pos)
			f.item, f.between = i, false
		case raw == ".":
			f.prev = "."
			continue
		default:
			// statementToken uses "*" for punctuation and opaque literals.
			if word != "*" || n > 1 || raw[0] >= '0' && raw[0] <= '9' {
				add(pos, i)
			}
			if f.prev == "" && (word == "SELECT" || word == "WITH" || word == "VALUES") {
				f.query = true
			}
			switch {
			case (len(frames) == 1 || f.query) && f.prev != "." && clauseStart(word, f.prev, s[n:]):
				finish(*f, pos)
				f.clause, f.body, f.item, f.between = pos, i, i, false
			case word == "BY" && (f.prev == "GROUP" || f.prev == "ORDER"):
				f.body, f.item = i, i
			case word == "AS":
				add(f.item, pos)
			case word == "BETWEEN" || word == "AND":
				f.between = word == "BETWEEN"
			case word != "*" || raw[0] == '"' || raw[0] == '[' || raw[0] == '`':
				if f.prev != "." || f.name < 0 {
					f.name = pos
				} else if !strings.HasPrefix(s[n:], ".") {
					add(f.name, i)
				}
				f.prev = word
				continue
			}
		}
		f.prev, f.name = word, -1
	}
	for i := len(frames) - 1; i >= 0; i-- {
		finish(frames[i], stop)
	}
	if first >= 0 {
		add(statement.lo, statement.hi)
	}
	return path
}
