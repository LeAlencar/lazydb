package rowdata

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestStatsDecimalGrammar(t *testing.T) {
	for raw, want := range map[string]string{
		"900719925474099312345678901234567890": "900719925474099312345678901234567890",
		"-.0050":                               "-0.005", "0012.": "12", "+3.1e-7": "0.00000031",
		"1E+3": "1000", "-0.0": "0", "1e-999": "0." + strings.Repeat("0", 998) + "1",
		strings.Repeat("1", MaxNumberBytes): strings.Repeat("1", MaxNumberBytes),
	} {
		n, ok := decimal(raw)
		if !ok || exactString(n) != want {
			t.Fatalf("decimal(%q) = %v, %v", raw, n, ok)
		}
	}
	for _, raw := range []string{"", ".", " 1", "1\n", "1,000", "1_2", "NaN", "Inf", "1/3", "0x10", "1p7", "1e1000", "1e-999999999", strings.Repeat("9", MaxNumberBytes+1)} {
		if _, ok := decimal(raw); ok {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestStatsBatches(t *testing.T) {
	labels := []string{"balance", "hidden"}
	metrics := []string{"row_count", "min", "max", "sum", "mean", "null_count", "empty_count", "invalid_count", "numeric_count"}
	s, err := NewStats(labels, nil, metrics, []bool{false, true})
	if err != nil {
		t.Fatal(err)
	}
	for _, batch := range []*db.QueryResult{
		{Columns: labels, Rows: [][]string{{"9007199254740993.10", "123"}, {"", "456"}, {"", "789"}}, Nulls: [][]bool{nil, {true}}},
		{Columns: labels, Rows: [][]string{{"-9007199254740993", "1"}, {"0.90", "2"}, {"NULL", "3"}, {"false", "4"}}},
	} {
		if err := s.Add(t.Context(), batch); err != nil {
			t.Fatal(err)
		}
	}
	got := s.Result(true)
	want := StatsResult{RowCount: 7, Truncated: true, Columns: []ColumnSummary{{Name: "balance", Metrics: map[string]any{
		"row_count": 7, "min": "-9007199254740993", "max": "9007199254740993.1", "sum": "1", "mean": "1/3",
		"null_count": 1, "empty_count": 1, "invalid_count": 2, "numeric_count": 3,
	}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
}

func TestStatsDistributionBound(t *testing.T) {
	var d Distribution
	d.add(strings.Repeat("x", MaxBucketBytes+1))
	for i := range 100_000 {
		d.add(strconv.Itoa(i))
	}
	d.add("0")
	d.add("11")
	if len(d.Values) != MaxBuckets || d.Values[0] != (Bucket{"0", 2}) || d.OtherCount != 100_002-MaxBuckets {
		t.Fatalf("%+v", d)
	}
}

func TestStatsRejectChangedBatchAndCancellation(t *testing.T) {
	s, err := NewStats([]string{"x"}, nil, []string{"sum"}, []bool{false})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Add(t.Context(), &db.QueryResult{Columns: []string{"y"}}); err == nil {
		t.Fatal("accepted changed schema")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Add(ctx, &db.QueryResult{Columns: []string{"x"}, Rows: [][]string{{"1"}}}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
