package rowdata

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestSampleHistogram(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values []string
		counts []int
		edge   string
	}{
		{"constant", []string{"-2", "-2.0", "-.2e1"}, []int{3}, "-2"},
		{"negative", []string{"-10", "-9", "-8", "-7", "-6", "-5", "-4", "-3", "-2"}, []int{1, 1, 1, 1, 1, 1, 1, 2}, "-9"},
		{"mixed", []string{"-.4", "0", "0.1", ".4", "NaN", "", "NULL", "1e1000"}, []int{1, 0, 0, 0, 1, 1, 0, 1}, "-0.3"},
		{"adjacent", []string{"9007199254740993.1", "9007199254740993.2", "9007199254740993.9"}, []int{1, 1, 0, 0, 0, 0, 0, 1}, "9007199254740993.2"},
		{"extreme", []string{"-1e999", "0", "1e999"}, []int{1, 0, 0, 0, 1, 0, 0, 1}, "-75" + strings.Repeat("0", 997)},
		{"text", []string{"text", ""}, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := &db.QueryResult{Columns: []string{"v"}}
			for _, value := range tc.values {
				data.Rows = append(data.Rows, []string{value})
			}
			p := NewSampleProfiler(data, 0)
			s := p.Summary()
			var counts []int
			for i, b := range s.Histogram {
				if i == 0 && (b.Lower != s.Min || b.Upper != tc.edge) ||
					i > 0 && b.Lower != s.Histogram[i-1].Upper ||
					i == len(s.Histogram)-1 && b.Upper != s.Max {
					t.Fatal("wrong bin boundaries", b)
				}
				counts = append(counts, b.Count)
			}
			if !slices.Equal(counts, tc.counts) || !reflect.DeepEqual(s, p.Summary()) {
				t.Fatalf("bins %v, want %v", counts, tc.counts)
			}
		})
	}
}

func TestSampleProfileBoundsAndAppend(t *testing.T) {
	data := &db.QueryResult{Columns: []string{"v"}, Rows: [][]string{{"99"}, {"0"}}, Nulls: [][]bool{{true}, nil}}
	p := NewSampleProfiler(data, 0)
	before := p.Summary()
	large := strings.Repeat("x", 1<<20)
	data.Rows = append(data.Rows, []string{large})
	for i := 3; i <= MaxProfileRows; i++ {
		data.Rows = append(data.Rows, []string{strconv.Itoa(i)})
	}
	s := p.Summary()
	if !s.DistinctLimited || p.seen != nil || s.Rows != MaxProfileRows || s.Nulls != 1 ||
		s.Invalid != 1 || s.Numeric != MaxProfileRows-2 || s.Max != "999" || s.Min != "0" ||
		len(s.Histogram) != 8 || len(before.Histogram) != 1 || before.Histogram[0] != (Bin{"0", "0", 1}) {
		t.Fatalf("unexpected sample %+v", s)
	}
	if single := NewColumnProfiler(data, 0).Summary(); single.Distinct != MaxProfileRows-1 || single.DistinctLimited || single.Histogram != nil {
		t.Fatalf("single-column stats changed: %+v", single)
	}
}
