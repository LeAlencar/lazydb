// Package completion builds SQL suggestions from visible catalog objects. It
// never submits the draft or infers relationships from similar column names.
package completion

import (
	"context"
	"strings"
	"unicode"

	"github.com/lealencar/lazydb/internal/db"
)

type Item struct {
	SQL, Detail string
}

type Matches struct {
	// Start and End delimit the token to replace, in runes.
	Start, End int
	Items      []Item
	Partial    bool
}

type source struct {
	table          db.TableInfo
	ref            string // raw SQL alias or quoted table name
	name           string
	alias, virtual bool
	columns        []string
}

func matches(t token, name string) bool {
	if t.raw != t.name {
		return t.name == name
	}
	return strings.EqualFold(t.name, name)
}

// Bind only visible references to catalog objects. An unknown or ambiguous
// name stays unresolved and cannot turn into a foreign-key suggestion.
func (s *builder) sources(ctx context.Context, refs []binding, tables []db.TableInfo, schema string, join bool) []source {
	var out []source
	lookups := 0
	for _, r := range refs {
		if ctx.Err() != nil {
			s.Partial = true
			break
		}
		if !join && s.qualifier.ident && s.key(s.qualifier) != s.key(r.name) {
			continue
		}
		ref := source{name: s.name(r.name), alias: r.alias, virtual: r.virtual, columns: r.columns}
		if r.table.ident && !(join && r.virtual) {
			if lookups == 8 {
				s.Partial = true
				break
			}
			lookups++
			count := 0
			for _, t := range tables {
				if !matches(r.table, t.Name) || r.owner.ident && !matches(r.owner, t.Schema) {
					continue
				}
				ref.table = t
				count++
				if (r.owner.ident || t.Schema == schema) && r.table.name == t.Name {
					count = 1
					break
				}
			}
			if count != 1 {
				ref.table = db.TableInfo{}
			} else if !r.virtual && !r.alias {
				ref.name = ref.table.Name
			}
		}
		ref.ref = s.quote(ref.name)
		if r.alias {
			ref.ref = r.name.raw
		}
		out = append(out, ref)
	}
	return out
}

// Limit materialized suggestions even when the explorer holds a large catalog.
// Users can always narrow the list by supplying a longer prefix.
const maxItems = 256

type builder struct {
	Matches
	driver       string
	before, stop int
	prefix       string
	qualifier    token
	seen         map[string]bool
}

func (s *builder) quote(name string) string {
	return db.QuoteIdentifier(s.driver, name)
}

func (s *builder) add(name, value, detail string) {
	if !strings.HasPrefix(strings.ToLower(name), s.prefix) || s.seen[value] || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return
	}
	if len(s.Items) == maxItems {
		s.Partial = true
		return
	}
	s.seen[value] = true
	s.Items = append(s.Items, Item{value, detail})
}

func (s *builder) table(schema, name string) string {
	if s.qualifier.ident {
		return s.quote(name)
	}
	return s.quote(schema) + "." + s.quote(name)
}

// Suggest uses the existing catalog snapshot. At most eight referenced tables
// are inspected, and only the needed metadata is requested.
func Suggest(ctx context.Context, b db.Backend, tables []db.TableInfo, sql string, caret int) Matches {
	if ctx.Err() != nil {
		return Matches{}
	}
	driver := b.Driver()
	f, ok := scan(sql, caret, driver)
	if !ok || ctx.Err() != nil {
		return Matches{}
	}
	s := builder{
		Matches: Matches{Start: f.start, End: f.end},
		driver:  driver,
		before:  f.before,
		stop:    -1,
		prefix:  strings.ToLower(f.prefix),
		seen:    map[string]bool{},
	}
	before := f.tokens[:f.before]
	if n := len(before); n >= 2 && before[n-1].raw == "." && before[n-2].ident {
		s.qualifier = before[n-2]
		before = before[:n-2]
	}
	var prev string
	if len(before) > 0 {
		prev = before[len(before)-1].keyword()
	}
	if prev == "JOIN" || prev == "ON" {
		s.stop = len(before) - 1
	}
	// A prefix such as WITH is still being replaced. Do not parse it as
	// a complete clause or let it declare a source.
	if f.end > f.start {
		f.tokens[f.before].ident = false
	}
	terms, ok := group(f.tokens, f.before)
	if !ok {
		return s.Matches
	}
	q := s.parse(terms, nil, false)
	if q == nil {
		return s.Matches
	}
	switch prev {
	case "JOIN", "FROM", "UPDATE", "INTO":
		if prev == "JOIN" {
			visible, local := s.visible(q)
			refs := s.sources(ctx, visible[:local], tables, b.DefaultSchema(), true)
			s.joins(ctx, b, refs, true)
		}
		if !s.qualifier.ident && (prev == "JOIN" || prev == "FROM") {
			s.ctes(q)
		}
		for _, t := range tables {
			if ctx.Err() != nil || len(s.Items) >= maxItems {
				s.Partial = true
				break
			}
			if s.qualifier.ident && !matches(s.qualifier, t.Schema) {
				continue
			}
			kind := "table"
			if t.IsView {
				kind = "view"
			}
			s.add(t.Name, s.table(t.Schema, t.Name), kind)
		}
		return s.Matches
	}

	visible, local := s.visible(q)
	refs := s.sources(ctx, visible, tables, b.DefaultSchema(), false)
	if prev == "ON" && !s.qualifier.ident && local == len(q.refs) && local <= len(refs) {
		s.joins(ctx, b, refs[:local], false)
	}
	if q.order && !s.qualifier.ident {
		for _, name := range s.labels(q, true) {
			s.add(name, s.quote(name), "projection")
		}
	}
	s.columns(ctx, b, refs, len(visible) > 1 || len(q.refs) != 1)
	if !s.qualifier.ident {
		for _, keyword := range []string{"SELECT", "FROM", "WHERE", "JOIN", "LEFT JOIN", "ON", "GROUP BY", "ORDER BY", "LIMIT", "HAVING", "COUNT(*)", "DISTINCT", "AND", "OR", "IS NULL", "AS", "WITH"} {
			s.add(keyword, keyword, "SQL")
		}
	}
	return s.Matches
}

func (s *builder) ctes(q *scope) {
	seen := map[string]bool{}
	for ; q != nil; q = q.parent {
		for _, cte := range q.ctes {
			key := s.key(cte.name)
			if !seen[key] {
				name := s.name(cte.name)
				s.add(name, s.quote(name), "CTE")
				seen[key] = true
			}
		}
	}
}

func (s *builder) columns(ctx context.Context, b db.Backend, refs []source, qualify bool) {
	for _, ref := range refs {
		if ctx.Err() != nil || len(s.Items) >= maxItems {
			s.Partial = true
			break
		}
		addColumn := func(name, detail string) {
			col := s.quote(name)
			if !s.qualifier.ident && qualify {
				col = ref.ref + "." + col
			}
			s.add(name, col, detail)
		}
		if ref.table.Name != "" {
			cols, err := b.DescribeTable(ctx, ref.table.Schema, ref.table.Name)
			if err != nil {
				s.Partial = true
				continue
			}
			for _, c := range cols {
				addColumn(c.Name, c.DataType+" · "+ref.table.Name)
			}
		} else if len(ref.columns) > 0 {
			for _, name := range ref.columns {
				addColumn(name, "projection · "+ref.name)
			}
		} else {
			continue
		}
		if !s.qualifier.ident && ref.alias {
			s.add(ref.name, ref.ref+".", "alias")
		}
	}
}

// Immediately after JOIN offer a table and its predicate. After ON consider
// both directions of the relationship with the last joined table.
func (s *builder) joins(ctx context.Context, b db.Backend, refs []source, includeTable bool) {
	if !includeTable && len(refs) > 0 && refs[len(refs)-1].virtual {
		return
	}
	for i, ref := range refs {
		if ctx.Err() != nil || len(s.Items) >= maxItems {
			s.Partial = true
			return
		}
		if ref.virtual || ref.table.Name == "" {
			continue
		}
		keys, err := b.ListForeignKeys(ctx, ref.table.Schema, ref.table.Name)
		if err != nil {
			s.Partial = true
			continue
		}
		for _, fk := range keys {
			if len(fk.Columns) == 0 || len(fk.Columns) != len(fk.References) {
				continue
			}
			if s.qualifier.ident && !matches(s.qualifier, fk.Schema) {
				continue
			}
			if includeTable {
				// A self-join needs an explicit alias to disambiguate.
				if ref.table.Name == fk.Table && ref.name == fk.Table {
					continue
				}
				target := s.table(fk.Schema, fk.Table)
				s.add(fk.Table, target+" ON "+s.predicate(ref.ref, s.quote(fk.Table), fk), "foreign key")
				continue
			}
			for j, target := range refs {
				if i == j || (i != len(refs)-1 && j != len(refs)-1) {
					continue
				}
				if !target.virtual && target.table.Schema == fk.Schema && target.table.Name == fk.Table {
					s.add(ref.name, s.predicate(ref.ref, target.ref, fk), "foreign key")
				}
			}
		}
	}
}

func (s *builder) predicate(left, right string, key db.ForeignKey) string {
	parts := make([]string, len(key.Columns))
	for i, col := range key.Columns {
		parts[i] = left + "." + s.quote(col) + " = " + right + "." + s.quote(key.References[i])
	}
	return strings.Join(parts, " AND ")
}
