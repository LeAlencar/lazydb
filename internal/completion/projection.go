package completion

import "strings"

// Explicit CTE column names replace all labels from the SELECT list.
func (s *builder) columnList(ts []term) []string {
	if len(ts)%2 == 0 {
		return nil
	}
	var names []string
	seen := map[string]bool{}
	for i, t := range ts {
		if i%2 == 1 {
			if t.raw != "," {
				return nil
			}
		} else if alias(t.token) && !seen[s.key(t.token)] {
			seen[s.key(t.token)] = true
			names = append(names, s.name(t.token))
		} else {
			return nil
		}
	}
	return names
}

// A sole wildcard can forward a known source without reading its metadata.
// Keep the result virtual so it never inherits the table's foreign keys.
func (s *builder) project(ts []term, parent *scope, explicit []string) binding {
	out := binding{virtual: true}
	if len(ts) > 1 && ts[0].keyword() == "VALUES" && ts[1].raw == "(" {
		out.columns = explicit
		return out
	}
	if !queryStart(ts) {
		return out
	}
	q := s.parse(ts, parent, false)
	if q == nil || len(q.list) == 0 {
		return out
	}
	if explicit != nil {
		out.columns = explicit
		return out
	}
	list := q.list
	if len(list) == 1 && list[0].raw == "*" && len(q.refs) == 1 {
		out = q.refs[0]
	} else if len(list) == 3 && list[1].raw == "." && list[2].raw == "*" {
		refs, _ := s.visible(q)
		for _, ref := range refs {
			if s.key(list[0].token) == s.key(ref.name) {
				out = ref
			}
		}
	} else {
		out.columns = s.labels(q, false)
	}
	out.name, out.alias, out.virtual = token{}, false, true
	return out
}

// The last word of an arbitrary expression need not be an alias. Require
// AS unless the preceding expression has a simple, recognizable shape.
func namedExpression(item []term) bool {
	n := len(item)
	if n >= 3 && item[n-2].keyword() == "AS" {
		return true
	}
	switch n {
	case 2:
		t := item[0]
		return alias(t.token) || t.raw == "(" || strings.HasPrefix(t.raw, "'") || t.raw[0] >= '0' && t.raw[0] <= '9'
	case 3:
		return alias(item[0].token) && item[1].raw == "("
	case 4:
		return item[0].ident && item[1].raw == "." && item[2].ident
	}
	return false
}

// Expose simple references and named expressions in projection order.
// Omit ambiguous labels, even when the duplicate occurs after the caret.
func (s *builder) labels(q *scope, aliasesOnly bool) []string {
	sources := map[string]int{}
	for _, ref := range q.refs {
		sources[s.key(ref.name)]++
	}
	var names []token
	count := map[string]int{}
	for list := q.list; len(list) > 0; {
		i := 0
		for i < len(list) && list[i].raw != "," {
			i++
		}
		item := list[:i]
		list = list[min(i+1, len(list)):]
		if i == 0 || !alias(item[i-1].token) {
			continue
		}
		named := namedExpression(item)
		simple := i == 1 && len(q.refs) == 1 ||
			i == 3 && item[1].raw == "." && sources[s.key(item[0].token)] == 1
		if named || simple {
			last := item[i-1].token
			count[s.key(last)]++
			if named || !aliasesOnly {
				names = append(names, last)
			}
		}
	}
	var out []string
	for _, name := range names {
		if count[s.key(name)] == 1 {
			out = append(out, s.name(name))
		}
	}
	return out
}
