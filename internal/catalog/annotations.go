package catalog

import (
	"errors"
	"strings"
	"unicode"
)

// Annotation is operator-supplied data. A missing column labels the table.
type Annotation struct {
	Schema      string `json:"schema" toml:"schema"`
	Table       string `json:"table" toml:"table"`
	Column      string `json:"column,omitempty" toml:"column"`
	Description string `json:"description,omitempty" toml:"description"`
	Sensitivity string `json:"sensitivity,omitempty" toml:"sensitivity"`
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
		if duplicate || a.Schema == "" || a.Table == "" || strings.ContainsRune(a.Schema+a.Table+a.Column, 0) ||
			a.Description == "" && a.Sensitivity == "" {
			return nil, errors.New("invalid or duplicate catalog annotation")
		}
		a.Description = singleLine(a.Description)
		a.Sensitivity = singleLine(a.Sensitivity)
		index[k] = a
	}
	return index, nil
}

func singleLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return '�'
		}
		return r
	}, s)
}
