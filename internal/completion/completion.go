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
	table db.TableInfo
	ref   string // raw SQL alias or quoted table name
	name  string
}

func matches(t token, name string) bool {
	if t.raw != t.name {
		return t.name == name
	}
	return strings.EqualFold(t.name, name)
}

func sources(tokens []token, tables []db.TableInfo, schema string, quote func(string) string) []source {
	var refs []source
	lookups := 0
	for i := 0; i+1 < len(tokens) && lookups < 8; i++ {
		switch tokens[i].keyword() {
		case "FROM", "JOIN", "UPDATE":
		default:
			continue
		}
		i++
		if !tokens[i].ident {
			continue
		}
		var owner token
		if i+2 < len(tokens) && tokens[i+1].raw == "." && tokens[i+2].ident {
			owner = tokens[i]
			i += 2
		}
		lookups++
		var found db.TableInfo
		count := 0
		for _, t := range tables {
			if !matches(tokens[i], t.Name) || owner.ident && !matches(owner, t.Schema) {
				continue
			}
			found = t
			count++
			if (owner.ident || t.Schema == schema) && tokens[i].name == t.Name {
				count = 1
				break
			}
		}
		if count != 1 {
			continue
		}
		ref := source{found, quote(found.Name), found.Name}
		if i+1 < len(tokens) && tokens[i+1].keyword() == "AS" {
			i++
		}
		if i+1 < len(tokens) && tokens[i+1].ident {
			switch tokens[i+1].keyword() {
			case "WHERE", "ON", "JOIN", "LEFT", "RIGHT", "INNER", "OUTER", "CROSS", "FULL", "ORDER", "GROUP", "HAVING", "LIMIT", "OFFSET", "FETCH", "USING", "SET", "FOR", "UNION", "WINDOW", "RETURNING":
			default:
				i++
				ref.ref, ref.name = tokens[i].raw, tokens[i].name
			}
		}
		refs = append(refs, ref)
	}
	return refs
}

// Limit materialized suggestions even when the explorer holds a large catalog.
// Users can always narrow the list by supplying a longer prefix.
const maxItems = 256

type builder struct {
	Matches
	quote     func(string) string
	prefix    string
	qualifier token
	seen      map[string]bool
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
	f, ok := scan(sql, caret)
	if !ok || ctx.Err() != nil {
		return Matches{}
	}
	driver := b.Driver()
	s := builder{
		Matches: Matches{Start: f.start, End: f.end},
		quote:   func(name string) string { return db.QuoteIdentifier(driver, name) },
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
	if prev == "JOIN" || prev == "ON" && !s.qualifier.ident {
		s.joins(ctx, b, sources(before, tables, b.DefaultSchema(), s.quote), prev == "JOIN")
	}
	switch prev {
	case "JOIN", "FROM", "UPDATE", "INTO":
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
	refs := sources(f.tokens, tables, b.DefaultSchema(), s.quote)
	for _, ref := range refs {
		if s.qualifier.ident && !matches(s.qualifier, ref.name) {
			continue
		}
		if ctx.Err() != nil || len(s.Items) >= maxItems {
			s.Partial = true
			break
		}
		cols, err := b.DescribeTable(ctx, ref.table.Schema, ref.table.Name)
		if err != nil {
			s.Partial = true
			continue
		}
		for _, c := range cols {
			col := s.quote(c.Name)
			if !s.qualifier.ident && len(refs) > 1 {
				col = ref.ref + "." + col
			}
			s.add(c.Name, col, c.DataType+" · "+ref.table.Name)
		}
		if !s.qualifier.ident && ref.name != ref.table.Name {
			s.add(ref.name, ref.ref+".", "alias")
		}
	}
	if !s.qualifier.ident {
		for _, keyword := range []string{"SELECT", "FROM", "WHERE", "JOIN", "LEFT JOIN", "ON", "GROUP BY", "ORDER BY", "LIMIT", "HAVING", "COUNT(*)", "DISTINCT", "AND", "OR", "IS NULL", "AS", "WITH"} {
			s.add(keyword, keyword, "SQL")
		}
	}
	return s.Matches
}

// Immediately after JOIN offer a table and its predicate. After ON consider
// both directions of the relationship with the last joined table.
func (s *builder) joins(ctx context.Context, b db.Backend, refs []source, includeTable bool) {
	for i, ref := range refs {
		if ctx.Err() != nil || len(s.Items) >= maxItems {
			s.Partial = true
			return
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
				if target.table.Schema == fk.Schema && target.table.Name == fk.Table {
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
