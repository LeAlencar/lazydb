package completion

import "strings"

// A term is one token or a parenthesized group. Only groups enclosing the
// caret are active. An opening parenthesis may still be awaiting its close.
type term struct {
	token
	inner  []term
	pos    int
	active bool
}

func group(tokens []token, before int) ([]term, bool) {
	var root term
	stack := []*term{&root}
	for i, t := range tokens {
		parent := stack[len(stack)-1]
		if t.raw == ")" {
			if len(stack) == 1 {
				return nil, false
			}
			parent.active = parent.active && before <= i
			stack = stack[:len(stack)-1]
			continue
		}
		parent.inner = append(parent.inner, term{token: t, pos: i})
		if t.raw == "(" {
			if len(stack) > 64 {
				return nil, false
			}
			g := &parent.inner[len(parent.inner)-1]
			g.active = i < before
			stack = append(stack, g)
		}
	}
	return root.inner, true
}

// A binding reserves its name even when the catalog cannot resolve it. This
// prevents a typo or an unsupported projection from exposing an outer alias.
type binding struct {
	name           token
	alias, virtual bool
	owner, table   token
	columns        []string
}

type scope struct {
	parent     *scope
	correlated bool
	ctes, refs []binding
	byName     map[string]binding
	list       []term
	order      bool
}

// Quoting a name introduced by the draft must preserve the spelling that
// the server would assign to it, including unquoted identifier folding.
func (s *builder) name(t token) string {
	if t.raw == t.name {
		switch s.driver {
		case "postgres", "cockroachdb":
			return strings.ToLower(t.name)
		case "oracle":
			return strings.ToUpper(t.name)
		}
	}
	return t.name
}

func (s *builder) key(t token) string {
	switch s.driver {
	case "postgres", "cockroachdb", "oracle", "clickhouse":
		return s.name(t)
	}
	return strings.ToLower(t.name)
}

// Visit the innermost scope first. Duplicates within a level are ambiguous,
// whereas a declaration in a nearer level hides all farther declarations.
// The local prefix is the only part eligible for JOIN predicates.
func (s *builder) visible(q *scope) (refs []binding, local int) {
	seen := map[string]bool{}
	for level := q; level != nil; level = level.parent {
		count := map[string]int{}
		for _, ref := range level.refs {
			count[s.key(ref.name)]++
		}
		for _, ref := range level.refs {
			key := s.key(ref.name)
			if !seen[key] && count[key] == 1 {
				refs = append(refs, ref)
			}
			seen[key] = true
		}
		if level == q {
			local = len(refs)
		}
		if !level.correlated {
			break
		}
	}
	return refs, local
}

func (s *builder) lookup(q *scope, name token) binding {
	key := s.key(name)
	for ; q != nil; q = q.parent {
		if cte, ok := q.byName[key]; ok {
			return cte
		}
	}
	return binding{name: name, table: name}
}

func alias(t token) bool {
	switch t.keyword() {
	case "AS", "FROM", "WHERE", "ON", "JOIN", "LEFT", "RIGHT", "INNER", "OUTER", "CROSS", "FULL", "NATURAL",
		"ORDER", "GROUP", "HAVING", "LIMIT", "OFFSET", "FETCH", "USING", "SET", "FOR", "UNION", "EXCEPT", "INTERSECT",
		"WINDOW", "RETURNING", "QUALIFY", "WITH", "SELECT", "LATERAL", "APPLY", "END", "NULL", "TRUE", "FALSE":
		return false
	}
	return t.ident && t.name != ""
}

func queryStart(ts []term) bool {
	return len(ts) > 0 && (ts[0].keyword() == "SELECT" || ts[0].keyword() == "WITH")
}

// Ordinary expression parentheses, including function calls, do not
// introduce a scope. Follow them only along the path to the caret.
func nestedQuery(ts []term) []term {
	if queryStart(ts) {
		return ts
	}
	for _, t := range ts {
		if t.active {
			return nestedQuery(t.inner)
		}
	}
	return nil
}

// A non-recursive CTE is visible only after its body. In particular, an
// active body cannot see the main SELECT's tables or the remaining CTEs.
func (s *builder) parse(ts []term, parent *scope, correlated bool) *scope {
	q := &scope{parent: parent, correlated: correlated}
	if len(ts) == 0 || ts[0].keyword() != "WITH" {
		return s.body(ts, q)
	}
	q.byName = map[string]binding{}
	ts = ts[1:]
	for {
		if len(ts) < 3 || !alias(ts[0].token) || ts[0].keyword() == "RECURSIVE" {
			return nil
		}
		name := ts[0].token
		key := s.key(name)
		if _, exists := q.byName[key]; exists {
			return nil
		}
		ts = ts[1:]
		var explicit []string
		if ts[0].raw == "(" {
			explicit = s.columnList(ts[0].inner)
			if explicit == nil {
				return nil
			}
			ts = ts[1:]
		}
		if len(ts) < 2 || ts[0].keyword() != "AS" || ts[1].raw != "(" {
			return nil
		}
		body := ts[1]
		if body.active {
			return s.parse(body.inner, q, false)
		}
		cte := s.project(body.inner, q, explicit)
		cte.name = name
		q.ctes = append(q.ctes, cte)
		q.byName[key] = cte
		ts = ts[2:]
		if len(ts) == 0 || ts[0].raw != "," {
			return s.body(ts, q)
		}
		ts = ts[1:]
	}
}

func (s *builder) body(ts []term, q *scope) *scope {
	start := 0
	inFrom, inOn := false, false
	var child []term
	for i := 0; i < len(ts); i++ {
		t := ts[i]
		word := t.keyword()
		if t.pos == s.stop || inOn && t.pos >= s.before && word == "JOIN" {
			break
		}
		switch word {
		case "UNION", "EXCEPT", "INTERSECT", "LATERAL", "APPLY":
			return nil
		case "SELECT":
			start = i + 1
		case "ON":
			inOn = t.pos < s.before
		case "FROM", "WHERE", "GROUP", "ORDER", "HAVING", "LIMIT", "OFFSET", "FETCH", "WINDOW", "QUALIFY", "RETURNING":
			if start != 0 {
				q.list = ts[start:i]
				start = 0
			}
			inFrom, inOn = word == "FROM", false
			if t.pos < s.before {
				q.order = word == "ORDER" && i+1 < len(ts) && ts[i+1].keyword() == "BY" && ts[i+1].pos < s.before
			}
		}
		if t.active {
			child = nestedQuery(t.inner)
		}
		if word != "FROM" && word != "JOIN" && word != "UPDATE" && !(inFrom && t.raw == ",") {
			continue
		}
		if i+1 == len(ts) {
			break
		}
		i++
		if ts[i].active {
			// A derived table is not correlated with its siblings.
			return s.parse(ts[i].inner, q, false)
		}
		if ts[i].keyword() == "LATERAL" {
			return nil
		}
		ref, n := s.reference(ts[i:], q)
		i += n - 1
		if ref.name.ident {
			q.refs = append(q.refs, ref)
		}
	}
	if start != 0 {
		q.list = ts[start:]
	}
	if len(q.list) > 0 && (q.list[0].keyword() == "DISTINCT" || q.list[0].keyword() == "ALL") {
		q.list = q.list[1:]
	}
	if child != nil {
		// A scalar or EXISTS subquery can refer to tables declared later
		// in the enclosing FROM, so descend after collecting those sources.
		return s.parse(child, q, true)
	}
	return q
}

func (s *builder) reference(ts []term, q *scope) (binding, int) {
	first := ts[0].token
	n := 1
	var ref binding
	switch {
	case first.raw == "(":
		ref = s.project(ts[0].inner, q, nil)
	case first.ident:
		if len(ts) >= 3 && ts[1].raw == "." && ts[2].ident {
			ref = binding{name: ts[2].token, owner: first, table: ts[2].token}
			n = 3
		} else {
			ref = s.lookup(q, first)
		}
		if n < len(ts) && ts[n].raw == "(" {
			// A table-valued function is not a catalog table.
			n++
			ref = binding{name: ref.name, virtual: true}
		}
	default:
		return ref, n
	}
	if n < len(ts) && ts[n].keyword() == "AS" {
		n++
	}
	if n < len(ts) && alias(ts[n].token) {
		ref.name, ref.alias = ts[n].token, true
		n++
		if n < len(ts) && ts[n].raw == "(" {
			ref = binding{name: ref.name, alias: true, virtual: true, columns: s.columnList(ts[n].inner)}
			n++
		}
	}
	return ref, n
}
