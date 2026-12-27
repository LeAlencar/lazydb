package rowdata

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestColumnProfileByPosition(t *testing.T) {
	d := &db.QueryResult{Columns: []string{"value", "value"}}
	p := NewColumnProfiler(d, 1)
	if got := p.Summary(); !reflect.DeepEqual(got, ColumnProfile{}) {
		t.Fatalf("empty profile: %+v", got)
	}
	d.AppendBatch(&db.QueryResult{
		Rows:  [][]string{{"2", ""}, {"2", ""}, {"2", "NULL"}, {"2", " 3"}},
		Nulls: [][]bool{{false, true}, nil, nil, nil},
	})
	text := p.Summary()
	if text.Nulls != 1 || text.Empty != 1 || text.Invalid != 2 || text.Numeric != 0 || text.Distinct != 3 ||
		text.Min != "" || text.Max != "" || text.Sum != "" || text.Mean != "" {
		t.Fatalf("text profile: %+v", text)
	}
	d.AppendBatch(&db.QueryResult{Rows: [][]string{
		{"2", "9007199254740993.10"}, {"2", "-9007199254740993"}, {"2", ".9e0"}, {"2", "NULL"},
	}})
	want := ColumnProfile{
		Rows: 8, Nulls: 1, Empty: 1, Invalid: 3, Numeric: 3, Distinct: 6,
		Min: "-9007199254740993", Max: "9007199254740993.1", Sum: "1", Mean: "1/3",
		Distribution: Distribution{Values: []Bucket{
			{"", 1}, {"NULL", 2}, {" 3", 1}, {"9007199254740993.10", 1}, {"-9007199254740993", 1}, {".9e0", 1},
		}},
	}
	for range 2 {
		if got := p.Summary(); !reflect.DeepEqual(got, want) || text.Distribution.Values[1].Count != 1 {
			t.Fatalf("profile changed across batches: %+v, previously %+v", got, text)
		}
	}
}

func TestColumnProfileBoundsAndSpellings(t *testing.T) {
	long := strings.Repeat("x", MaxBucketBytes+1)
	d := &db.QueryResult{Columns: []string{"value"}, Rows: [][]string{{long}, {long}, {"1.0"}}}
	for i := 1; i <= MaxProfileRows; i++ {
		d.Rows = append(d.Rows, []string{strconv.Itoa(i)})
	}
	p := NewColumnProfiler(d, 0)
	got := p.Summary()
	dist := got.Distribution
	if got.Rows != MaxProfileRows || got.Distinct != MaxProfileRows-1 || len(p.seen) != got.Distinct ||
		got.Max != strconv.Itoa(MaxProfileRows-3) || len(dist.Values) != MaxBuckets ||
		dist.OtherCount != MaxProfileRows-MaxBuckets || dist.Values[0].Value != "1.0" || dist.Values[1].Value != "1" {
		t.Fatalf("bad sample limits: %+v", got)
	}
}
