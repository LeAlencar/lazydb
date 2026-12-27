// Package chart plots a single series in result order. Callers supply masked
// data. The original decimal strings remain available alongside the geometry.
package chart

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
)

const MaxRows = 500
const maxField = 256

type Spec struct {
	Kind string `json:"kind"`
	X    string `json:"x"`
	Y    string `json:"y"`
	Unit string `json:"unit"`
}

func (s Spec) Validate() error {
	for _, field := range []string{s.X, s.Y, s.Unit} {
		if len(field) > maxField || !utf8.ValidString(field) {
			return errors.New("chart fields must be UTF-8 up to 256 bytes")
		}
	}
	switch s.Kind {
	case "line", "bar":
		if strings.TrimSpace(s.X) == "" || strings.TrimSpace(s.Y) == "" || s.X == s.Y {
			return errors.New("line and bar charts need distinct x and y column names")
		}
	case "auto":
		if s.X != "" || s.Y != "" {
			return errors.New("use line or bar to specify chart columns")
		}
	default:
		return errors.New("expected chart type line, bar or auto")
	}
	return nil
}

type point struct {
	label, text string
	value       float64
	missing     bool
}

type Plot struct {
	spec      Spec
	points    []point
	low, high float64 // always include zero
	missing   int
}

func column(names []string, name string) int {
	index := -1
	for i, n := range names {
		if n == name {
			if index != -1 {
				return -1
			}
			index = i
		}
	}
	return index
}

// Don't interpret a parseable text ID as a measure. Require numeric metadata,
// unique nonnumeric labels, and either all ordered dates or no dates.
func infer(data *db.QueryResult) (Spec, bool) {
	if len(data.Columns) != 2 || len(data.Numeric) != 2 || data.Numeric[0] == data.Numeric[1] || len(data.Rows) == 0 {
		return Spec{}, false
	}
	x := 0
	if data.Numeric[0] {
		x = 1
	}
	s := Spec{Kind: "bar", X: data.Columns[x], Y: data.Columns[1-x]}
	seen := make(map[string]bool)
	for i, row := range data.Rows {
		if len(row[x]) > maxField {
			return Spec{}, false
		}
		label := strings.TrimSpace(row[x])
		_, err := strconv.ParseFloat(label, 64)
		if data.IsNull(i, x) || data.IsBinary(i, x) || label == "" || seen[label] || err == nil || decimal.MatchString(label) || label == "true" || label == "false" {
			return Spec{}, false
		}
		seen[label] = true
		_, err = time.Parse(time.DateOnly, label)
		if err == nil {
			if i > 0 && (s.Kind != "line" || label <= strings.TrimSpace(data.Rows[i-1][x])) {
				return Spec{}, false
			}
			s.Kind = "line"
		} else if s.Kind == "line" {
			return Spec{}, false
		}
	}
	return s, s.Validate() == nil
}

var decimal = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

// New returns a nil plot only when auto cannot choose confidently. Callers
// keep the table in that case. Explicit mappings fail closed on bad values.
func New(s Spec, data *db.QueryResult) (*Plot, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if len(data.Rows) > MaxRows {
		return nil, errors.New("chart exceeds 500 rows")
	}
	auto := s.Kind == "auto"
	if auto {
		inferred, ok := infer(data)
		if !ok {
			return nil, nil
		}
		inferred.Unit = s.Unit
		s = inferred
	}
	x, y := column(data.Columns, s.X), column(data.Columns, s.Y)
	if x < 0 || y < 0 {
		return nil, errors.New("chart columns must each match exactly one result label")
	}
	p := &Plot{spec: s}
	for i, row := range data.Rows {
		pt := point{label: row[x], text: row[y], missing: data.IsNull(i, y)}
		if data.IsNull(i, x) {
			pt.label = "SQL NULL"
		} else if pt.label == "" {
			pt.label = "(empty)"
		}
		if len(pt.label) > maxField || len(pt.text) > maxField {
			if auto {
				return nil, nil
			}
			return nil, errors.New("chart labels and values must be at most 256 bytes")
		}
		if pt.missing {
			p.missing++
			pt.text = "missing"
		} else {
			n, err := strconv.ParseFloat(pt.text, 64)
			mantissa, _, _ := strings.Cut(strings.ToLower(pt.text), "e")
			underflow := n == 0 && strings.ContainsAny(mantissa, "123456789")
			if err != nil || !decimal.MatchString(pt.text) || underflow || data.IsBinary(i, y) {
				if auto {
					return nil, nil
				}
				return nil, errors.New("chart y column requires unmasked finite decimal values or NULL")
			}
			pt.value = n
			p.low, p.high = min(p.low, n), max(p.high, n)
		}
		p.points = append(p.points, pt)
	}
	if auto && p.missing == len(p.points) {
		return nil, nil
	}
	return p, nil
}

// Scale before subtraction so opposite extremes cannot overflow.
func (p *Plot) fraction(value float64) float64 {
	scale := max(-p.low, p.high)
	if scale == 0 {
		return .5
	}
	return (value/scale - p.low/scale) / (p.high/scale - p.low/scale)
}

func (p *Plot) title() string {
	title := p.spec.Y
	if p.spec.Unit != "" {
		title += " (" + p.spec.Unit + ")"
	}
	return title + " by " + p.spec.X + " · " + p.spec.Kind + " chart"
}

const Skipped = "Chart skipped. Supply unambiguous columns or choose line or bar explicitly."
