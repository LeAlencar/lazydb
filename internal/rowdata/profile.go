package rowdata

import (
	"math/big"
	"slices"

	"github.com/lealencar/lazydb/internal/db"
)

// MaxProfileRows covers a full interactive SQL result. Keep a separate
// ceiling on the distinct set even if the grid grows in the future.
const MaxProfileRows = 1000

// ColumnProfiler follows one source position in an append-only grid. Unlike
// streaming stats, it can borrow the loaded strings for exact distinct counts.
type ColumnProfiler struct {
	data         *db.QueryResult
	stats        columnStats
	seen         map[string]struct{}
	rows, binary int
	points       []*big.Rat // only for the multi-column overview
	hashed       int
}

func NewColumnProfiler(data *db.QueryResult, col int) *ColumnProfiler {
	return &ColumnProfiler{
		data:  data,
		stats: columnStats{index: col, distribution: &Distribution{}},
		seen:  make(map[string]struct{}),
	}
}

// NewSampleProfiler adds a histogram and caps the text hashed for exact
// cardinality at 1 MiB per column. A wide grid can contain very large cells.
// Keep counting all rows even when the distinct count becomes unavailable.
func NewSampleProfiler(data *db.QueryResult, col int) *ColumnProfiler {
	p := NewColumnProfiler(data, col)
	p.points = []*big.Rat{}
	return p
}

type ColumnProfile struct {
	Rows, Nulls, Empty, Binary, Distinct, Numeric, Invalid int
	Min, Max, Sum, Mean                                    string
	Distribution                                           Distribution
	DistinctLimited                                        bool
	Histogram                                              []Bin
}

// Summary consumes only new rows. Binary display strings may look like
// numbers or empty text, so count them separately and never expose them.
func (p *ColumnProfiler) Summary() ColumnProfile {
	c := &p.stats
	for p.rows < min(len(p.data.Rows), MaxProfileRows) {
		i := p.rows
		p.rows++
		switch {
		case p.data.IsNull(i, c.index):
			c.nulls++
		case p.data.IsBinary(i, c.index):
			p.binary++
		default:
			text := p.data.Rows[i][c.index]
			if p.points != nil && len(text) > (1<<20)-p.hashed {
				p.seen = nil
			}
			if p.seen != nil {
				p.seen[text] = struct{}{}
				p.hashed += len(text)
			}
			if n := c.add(text, true); n != nil && p.points != nil {
				p.points = append(p.points, n)
			}
		}
	}
	s := ColumnProfile{
		Rows: p.rows, Nulls: c.nulls, Empty: c.empty, Binary: p.binary,
		Distinct: len(p.seen), Numeric: c.numeric, Invalid: c.invalid,
		DistinctLimited: p.seen == nil,
		Distribution:    Distribution{Values: slices.Clone(c.distribution.Values), OtherCount: c.distribution.OtherCount},
	}
	if c.numeric > 0 {
		s.Min, s.Max = exactString(c.min), exactString(c.max)
		s.Sum, s.Mean = exactString(&c.sum), c.mean()
		if p.points != nil {
			s.Histogram = histogram(p.points, c.min, c.max)
		}
	}
	return s
}
