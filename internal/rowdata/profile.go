package rowdata

import (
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
}

func NewColumnProfiler(data *db.QueryResult, col int) *ColumnProfiler {
	return &ColumnProfiler{
		data:  data,
		stats: columnStats{index: col, distribution: &Distribution{}},
		seen:  make(map[string]struct{}),
	}
}

type ColumnProfile struct {
	Rows, Nulls, Empty, Binary, Distinct, Numeric, Invalid int
	Min, Max, Sum, Mean                                    string
	Distribution                                           Distribution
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
			p.seen[text] = struct{}{}
			c.add(text, true)
		}
	}
	s := ColumnProfile{
		Rows: p.rows, Nulls: c.nulls, Empty: c.empty, Binary: p.binary,
		Distinct: len(p.seen), Numeric: c.numeric, Invalid: c.invalid,
		Distribution: Distribution{Values: slices.Clone(c.distribution.Values), OtherCount: c.distribution.OtherCount},
	}
	if c.numeric > 0 {
		s.Min, s.Max = exactString(c.min), exactString(c.max)
		s.Sum, s.Mean = exactString(&c.sum), c.mean()
	}
	return s
}
