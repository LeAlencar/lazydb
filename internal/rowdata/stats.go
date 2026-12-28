package rowdata

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
)

const (
	MaxNumberBytes = 256
	MaxBuckets     = 10
	MaxBucketBytes = 128
)

// Restrict Rat.SetString to base-ten values. Bound both the coefficient and
// the exponent before any arbitrary-precision arithmetic or expansion.
var decimalPattern = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]{1,3})?$`)

func decimal(s string) (*big.Rat, bool) {
	if len(s) > MaxNumberBytes || !decimalPattern.MatchString(s) {
		return nil, false
	}
	return new(big.Rat).SetString(s)
}

// Recurring means have no finite decimal representation. Keep them exact.
func exactString(n *big.Rat) string {
	if digits, exact := n.FloatPrec(); exact {
		return n.FloatString(digits)
	}
	return n.RatString()
}

type Bucket struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

type Distribution struct {
	Values     []Bucket `json:"values"`
	OtherCount int      `json:"other_count"`
}

// Keep the first distinct spellings, never evict a bucket and count every
// remaining occurrence in OtherCount. No sorting or frequency estimates.
func (d *Distribution) add(value string) {
	if len(value) <= MaxBucketBytes && utf8.ValidString(value) {
		for i := range d.Values {
			if d.Values[i].Value == value {
				d.Values[i].Count++
				return
			}
		}
		if len(d.Values) < MaxBuckets {
			d.Values = append(d.Values, Bucket{strings.Clone(value), 1})
			return
		}
	}
	d.OtherCount++
}

type columnStats struct {
	index                          int
	nulls, empty, invalid, numeric int
	min, max                       *big.Rat
	sum                            big.Rat
	distribution                   *Distribution
}

// Return the parsed value for optional sample histograms. Treat it as
// immutable since it may also be the current minimum or maximum.
func (c *columnStats) add(text string, numeric bool) *big.Rat {
	if c.distribution != nil {
		c.distribution.add(text)
	}
	if text == "" {
		c.empty++
		return nil
	}
	if !numeric {
		return nil
	}
	n, ok := decimal(text)
	if !ok {
		c.invalid++
		return nil
	}
	c.numeric++
	c.sum.Add(&c.sum, n)
	if c.min == nil || n.Cmp(c.min) < 0 {
		c.min = n
	}
	if c.max == nil || n.Cmp(c.max) > 0 {
		c.max = n
	}
	return n
}

func (c *columnStats) mean() string {
	return exactString(new(big.Rat).Quo(&c.sum, big.NewRat(int64(c.numeric), 1)))
}

func (c *columnStats) value(metric string, rows int) any {
	switch metric {
	case "row_count":
		return rows
	case "null_count":
		return c.nulls
	case "empty_count":
		return c.empty
	case "invalid_count":
		return c.invalid
	case "numeric_count":
		return c.numeric
	case "distribution":
		return c.distribution
	}
	if c.numeric == 0 {
		return nil
	}
	switch metric {
	case "min":
		return exactString(c.min)
	case "max":
		return exactString(c.max)
	case "sum":
		return exactString(&c.sum)
	case "mean":
		return c.mean()
	}
	return nil
}

// Stats consumes a snapshot or consecutive StreamRead batches. Only visible
// selected columns get accumulators. It retains no source rows.
type Stats struct {
	labels, metrics []string
	columns         []columnStats
	rows            int
	numeric         bool
}

func NewStats(labels, selected, metrics []string, hidden []bool) (*Stats, error) {
	if len(labels) != len(hidden) {
		return nil, errors.New("invalid column mask")
	}
	s := &Stats{labels: labels, metrics: metrics}
	for _, metric := range metrics {
		switch metric {
		case "row_count", "null_count", "empty_count", "distribution":
		default:
			s.numeric = true
		}
	}
	if len(selected) == 0 {
		selected = labels
	}
	for i, name := range selected {
		j := slices.Index(labels, name)
		if j < 0 {
			return nil, fmt.Errorf("stats column %d not found", i+1)
		}
		if hidden[j] {
			continue
		}
		if slices.Contains(labels[j+1:], name) {
			return nil, fmt.Errorf("ambiguous stats column %d, use unique labels", i+1)
		}
		c := columnStats{index: j}
		if slices.Contains(metrics, "distribution") {
			c.distribution = &Distribution{Values: []Bucket{}}
		}
		s.columns = append(s.columns, c)
	}
	return s, nil
}

func (s *Stats) Add(ctx context.Context, batch *db.QueryResult) error {
	if !slices.Equal(batch.Columns, s.labels) {
		return errors.New("stats input columns changed")
	}
	for i, row := range batch.Rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(row) != len(s.labels) {
			return errors.New("inconsistent stats row")
		}
		s.rows++
		for j := range s.columns {
			c := &s.columns[j]
			if batch.IsNull(i, c.index) {
				c.nulls++
				continue
			}
			c.add(row[c.index], s.numeric)
		}
	}
	return ctx.Err()
}

type StatsResult struct {
	RowCount  int             `json:"row_count"`
	Truncated bool            `json:"truncated"`
	Columns   []ColumnSummary `json:"columns"`
}

type ColumnSummary struct {
	Name    string         `json:"name"`
	Metrics map[string]any `json:"metrics"`
}

func (s *Stats) Result(truncated bool) StatsResult {
	result := StatsResult{RowCount: s.rows, Truncated: truncated, Columns: make([]ColumnSummary, len(s.columns))}
	for i := range s.columns {
		c := &s.columns[i]
		values := make(map[string]any, len(s.metrics))
		for _, metric := range s.metrics {
			values[metric] = c.value(metric, s.rows)
		}
		result.Columns[i] = ColumnSummary{Name: s.labels[c.index], Metrics: values}
	}
	return result
}
