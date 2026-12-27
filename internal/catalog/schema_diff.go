package catalog

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/lealencar/lazydb/internal/db"
)

// Schema is an uncapped catalog read. Its private definitions may include
// expressions with literals. Only the redacted change records leave this package.
type Schema struct {
	Connection string        `json:"connection"`
	Driver     string        `json:"driver"`
	Schema     string        `json:"schema"`
	Objects    int           `json:"objects"`
	Issues     []SchemaIssue `json:"issues"`
	items      map[Item]Properties
	missing    map[section]bool
}

type section struct{ object, kind string }

type SchemaIssue struct {
	Status  string `json:"status"`
	Kind    string `json:"kind"`
	Object  string `json:"object,omitempty"`
	Message string `json:"message"`
}

// Keep names separate. Dots and punctuation are legal in identifiers.
type Item struct {
	Object string `json:"object"`
	Kind   string `json:"kind"`
	Name   string `json:"name,omitempty"`
}

type Properties map[string]any

type Change struct {
	Item
	Change string     `json:"change"`
	Fields []string   `json:"changed_fields,omitempty"`
	Before Properties `json:"before,omitempty"`
	After  Properties `json:"after,omitempty"`
}

type SchemaDiff struct {
	From              Schema   `json:"from"`
	To                Schema   `json:"to"`
	DifferentDialects bool     `json:"different_dialects"`
	Partial           bool     `json:"partial"`
	Changes           []Change `json:"changes"`
}

func (s *Schema) unavailable(object, kind, status, message string) {
	key := section{object, kind}
	if s.missing[key] {
		return
	}
	s.missing[key] = true
	s.Issues = append(s.Issues, SchemaIssue{status, kind, object, message})
}

func (s Schema) skipped(k Item) bool {
	return s.missing[section{"", k.Kind}] || s.missing[section{k.Object, k.Kind}] || s.missing[section{k.Object, "all"}]
}

// ReadSchema uses the same default schema as context. Queries run through the
// read-only drivers with a zero stream limit, independent of CLI row limits.
func ReadSchema(ctx context.Context, b db.Backend, connection string) (Schema, error) {
	s := Schema{
		Connection: connection, Driver: b.Driver(), Schema: b.DefaultSchema(),
		Issues: []SchemaIssue{}, items: map[Item]Properties{}, missing: map[section]bool{},
	}
	queries, err := schemaQueries(ctx, b)
	if err != nil {
		return Schema{}, err
	}
	var objects []string
	for _, q := range queries {
		if err := ctx.Err(); err != nil {
			return Schema{}, err
		}
		if s.Driver == "sqlite" && q.kind != "object" {
			// A broken view must not prevent inspection of unrelated tables.
			for _, object := range objects {
				if err := s.read(ctx, b, q, object, object); err != nil {
					return Schema{}, err
				}
			}
		} else if err := s.read(ctx, b, q, "", s.Schema); err != nil {
			return Schema{}, err
		}
		if q.kind == "object" {
			for _, k := range sortedItems(s.items) {
				objects = append(objects, k.Object)
				p := s.items[k]
				if s.Driver == "sqlite" && p["type"] == "table" {
					decl, _ := p["definition"].(string)
					s.sqliteChecks(k.Object, decl)
				}
				if p["type"] == "virtual" {
					s.unavailable(k.Object, "virtual_table", "unsupported", "Module-specific declarations are available only in the stored table definition.")
				}
			}
		}
	}
	s.Objects = len(objects)
	columns := map[string]bool{}
	for k, p := range s.items {
		if k.Kind == "column" {
			columns[k.Object] = true
		}
		if incomplete(k.Kind, p) {
			s.unavailable(k.Object, k.Kind, "partial", "Incomplete catalog definition. Check visibility and referenced objects.")
		}
	}
	for _, object := range objects {
		if !columns[object] && !s.skipped(Item{Object: object, Kind: "column"}) {
			s.unavailable(object, "column", "partial", "No columns visible. The object may be empty, inaccessible or invalid.")
		}
	}
	if s.Driver != "sqlite" {
		s.Issues = append(s.Issues, SchemaIssue{"visibility", "object", "", "Catalog visibility depends on the connected role. Hidden objects or declarations may be omitted."})
	}
	slices.SortFunc(s.Issues, func(a, b SchemaIssue) int {
		return cmp.Or(strings.Compare(a.Object, b.Object), strings.Compare(a.Kind, b.Kind), strings.Compare(a.Status, b.Status))
	})
	return s, ctx.Err()
}

// Each SELECT returns the object, member name and the listed properties.
// Composite terms are ordered by the catalog's key ordinal, never by name.
// On error even a previously delivered batch is excluded from the comparison.
func (s *Schema) read(ctx context.Context, b db.Backend, q schemaQuery, object string, arg any) error {
	fields := strings.Fields(q.fields)
	truncated, err := db.StreamRead(ctx, b, q.sql, 0, func(batch *db.QueryResult) error {
		if len(batch.Columns) != len(fields)+2 {
			return errors.New("unexpected catalog projection")
		}
		for i, row := range batch.Rows {
			key := Item{row[0], q.kind, row[1]}
			if q.kind == "object" {
				key.Name = ""
			}
			if fields[0] == "kind" {
				key.Kind = row[2]
			}
			if key.Kind != "object" && s.items[Item{Object: key.Object, Kind: "object"}] == nil {
				s.unavailable(key.Object, "all", "partial", "Member metadata appeared outside the visible object list. The catalog may have changed.")
				continue
			}
			props := s.items[key]
			if props == nil {
				props = Properties{}
				s.items[key] = props
			}
			for j, field := range fields {
				if field == "kind" || key.Kind != "foreign_key" && (strings.HasPrefix(field, "target_") || strings.HasPrefix(field, "on_")) {
					continue
				}
				var v any = row[j+2]
				if batch.IsNull(i, j+2) {
					v = nil
				}
				switch field {
				case "nullable", "unique", "strict", "without_rowid", "partial", "valid", "disabled", "untrusted", "computed", "hidden", "filtered", "included":
					switch v {
					case "1", "true", "t", "YES", "Y", "UNIQUE":
						v = true
					case "0", "false", "f", "NO", "N", "NONUNIQUE":
						v = false
					}
				}
				switch field {
				case "columns", "target_columns", "directions", "collations", "expressions", "prefix_lengths", "included":
					terms, _ := props[field].([]any)
					props[field] = append(terms, v)
				default:
					if prev, exists := props[field]; exists && prev != v {
						return errors.New("ambiguous catalog entry")
					}
					props[field] = v
				}
			}
		}
		return nil
	}, arg)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || truncated {
		if q.kind == "object" {
			return errors.New("cannot list schema objects")
		}
		for _, kind := range strings.Fields(q.kind) {
			s.unavailable(object, kind, "unavailable", "Catalog lookup failed. Check permissions and server support.")
		}
	}
	return nil
}

func incomplete(kind string, p Properties) bool {
	missingTerm := func(field string) bool {
		terms, _ := p[field].([]any)
		return len(terms) == 0 || slices.Contains(terms, nil)
	}
	switch kind {
	case "object":
		return p["type"] == "view" && p["definition"] == nil
	case "column":
		return p["type"] == nil || p["computed"] == true && p["generated_expression"] == nil
	case "primary_key", "unique":
		return missingTerm("columns")
	case "foreign_key":
		return missingTerm("columns") || p["target_table"] == nil || missingTerm("target_columns")
	case "index":
		return p["filtered"] == true && p["predicate"] == nil
	case "check", "default":
		return p["expression"] == nil && p["definition"] == nil
	}
	return false
}

func sortedItems(items map[Item]Properties) []Item {
	return slices.SortedFunc(maps.Keys(items), func(a, b Item) int {
		if a.Object != b.Object {
			return strings.Compare(a.Object, b.Object)
		}
		if a.Kind == "object" && b.Kind != "object" {
			return -1
		}
		if b.Kind == "object" && a.Kind != "object" {
			return 1
		}
		return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.Name, b.Name))
	})
}

// Compare the full expression text, but never print SQL definitions or defaults.
// ChangedFields distinguishes two different expressions even when both are present.
func publicProperties(props Properties) Properties {
	result := maps.Clone(props)
	for _, field := range []string{"definition", "default", "predicate", "generated_expression", "expression", "expressions"} {
		if result[field] != nil {
			if parts, ok := result[field].([]any); ok {
				if slices.ContainsFunc(parts, func(v any) bool { return v != nil }) {
					result[field] = "present"
				} else {
					delete(result, field)
				}
			} else {
				result[field] = "present"
			}
		}
	}
	return result
}

func CompareSchemas(ctx context.Context, from, to Schema) (SchemaDiff, error) {
	d := SchemaDiff{
		From: from, To: to, DifferentDialects: from.Driver != to.Driver,
		Partial: len(from.missing)+len(to.missing) > 0, Changes: []Change{},
	}
	all := maps.Clone(from.items)
	maps.Copy(all, to.items)
	for _, k := range sortedItems(all) {
		if err := ctx.Err(); err != nil {
			return SchemaDiff{}, err
		}
		if from.skipped(k) || to.skipped(k) {
			continue
		}
		a, b := from.items[k], to.items[k]
		c := Change{Item: k}
		switch {
		case a == nil:
			c.Change = "to_only"
		case b == nil:
			c.Change = "from_only"
		default:
			c.Change = "changed"
			fields := maps.Clone(a)
			maps.Copy(fields, b)
			for field := range fields {
				av, aok := a[field]
				bv, bok := b[field]
				// Only compare attributes that both dialects can report.
				if d.DifferentDialects && (!aok || !bok) {
					continue
				}
				if field == "target_schema" && av == from.Schema && bv == to.Schema {
					continue
				}
				if aok != bok || !reflect.DeepEqual(av, bv) {
					c.Fields = append(c.Fields, field)
				}
			}
			if len(c.Fields) == 0 {
				continue
			}
			slices.Sort(c.Fields)
		}
		c.Before = publicProperties(a)
		c.After = publicProperties(b)
		d.Changes = append(d.Changes, c)
	}
	return d, ctx.Err()
}
