package catalog

import (
	"errors"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Annotation is operator-supplied data. A missing column labels the table.
type Annotation struct {
	Schema        string                 `json:"schema" toml:"schema"`
	Table         string                 `json:"table" toml:"table"`
	Column        string                 `json:"column,omitempty" toml:"column"`
	Description   string                 `json:"description,omitempty" toml:"description"`
	Sensitivity   string                 `json:"sensitivity,omitempty" toml:"sensitivity"`
	Terms         []BusinessTerm         `json:"terms,omitempty" toml:"terms"`
	Relationships []BusinessRelationship `json:"business_relationships,omitempty" toml:"business_relationships"`
}

type BusinessTerm struct {
	Name       string   `json:"name" toml:"name"`
	Definition string   `json:"definition" toml:"definition"`
	Synonyms   []string `json:"synonyms,omitempty" toml:"synonyms"`
	Metric     string   `json:"metric,omitempty" toml:"metric"`
}

// BusinessRelationship documents ordered column pairs in one schema.
// It never contributes to the database's foreign key graph.
type BusinessRelationship struct {
	Description string   `json:"description" toml:"description"`
	Columns     []string `json:"columns" toml:"columns"`
	TargetTable string   `json:"target_table" toml:"target_table"`
	Targets     []string `json:"target_columns" toml:"target_columns"`
}

type annotationKey struct {
	Name
	column string
}

type Annotations map[annotationKey]Annotation

// IndexAnnotations has no lookup side effects. Only exact catalog matches
// can contribute to a result, including its size and omission counts.
func IndexAnnotations(entries []Annotation) (Annotations, error) {
	index := make(Annotations, len(entries))
	for _, a := range entries {
		k := annotationKey{Name{a.Schema, a.Table}, a.Column}
		_, duplicate := index[k]
		empty := a.Description == "" && a.Sensitivity == "" && len(a.Terms)+len(a.Relationships) == 0
		if duplicate || empty || a.Schema == "" || a.Table == "" || strings.ContainsRune(a.Schema+a.Table+a.Column, 0) || !a.normalizeGlossary() {
			return nil, errors.New("invalid or duplicate catalog annotation")
		}
		a.Description = singleLine(a.Description)
		a.Sensitivity = singleLine(a.Sensitivity)
		index[k] = a
	}
	return index, nil
}

func foldTerm(s string) string {
	return norm.NFC.String(cases.Fold().String(strings.TrimSpace(s)))
}

// Own the indexed slices so normalization cannot change the input, nor
// can subsequent edits change the validated pairs in a live policy.
func (a *Annotation) normalizeGlossary() bool {
	a.Terms = slices.Clone(a.Terms)
	names := make(map[string]bool)
	for i := range a.Terms {
		t := &a.Terms[i]
		if strings.TrimSpace(t.Name) == "" || strings.TrimSpace(t.Definition) == "" {
			return false
		}
		t.Name, t.Definition, t.Metric = singleLine(t.Name), singleLine(t.Definition), singleLine(t.Metric)
		name := foldTerm(t.Name)
		if names[name] {
			return false
		}
		names[name] = true
		seen := map[string]bool{name: true}
		t.Synonyms = slices.Clone(t.Synonyms)
		for j, alias := range t.Synonyms {
			t.Synonyms[j] = singleLine(alias)
			key := foldTerm(t.Synonyms[j])
			if strings.TrimSpace(alias) == "" || seen[key] {
				return false
			}
			seen[key] = true
		}
	}
	a.Relationships = slices.Clone(a.Relationships)
	for i := range a.Relationships {
		r := &a.Relationships[i]
		if a.Column != "" || strings.TrimSpace(r.Description) == "" || r.TargetTable == "" || strings.ContainsRune(r.TargetTable, 0) ||
			len(r.Columns) == 0 || len(r.Columns) != len(r.Targets) {
			return false
		}
		for _, side := range [][]string{r.Columns, r.Targets} {
			seen := make(map[string]bool)
			for _, col := range side {
				if col == "" || strings.ContainsRune(col, 0) || seen[col] {
					return false
				}
				seen[col] = true
			}
		}
		r.Description = singleLine(r.Description)
		r.Columns, r.Targets = slices.Clone(r.Columns), slices.Clone(r.Targets)
	}
	return true
}

func singleLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return '�'
		}
		return r
	}, s)
}
