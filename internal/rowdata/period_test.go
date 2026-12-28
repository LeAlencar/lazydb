package rowdata

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestComparePeriodsTotals(t *testing.T) {
	result := func(v ...string) *db.QueryResult {
		data := &db.QueryResult{Columns: []string{"id", "n"}}
		for i, value := range v {
			data.Rows = append(data.Rows, []string{string(rune('a' + i)), value})
			data.Nulls = append(data.Nulls, []bool{false, value == "NULL"})
		}
		return data
	}
	for _, tc := range []struct {
		name          string
		before, after *db.QueryResult
		want          PeriodTotal
	}{
		{"exact", result("9007199254740993.01", "-9007199254740992.91", ".2"), result("4e-1"),
			PeriodTotal{Column: "n", Before: new("0.3"), After: new("0.4"), Difference: new("0.1"), AbsoluteDifference: new("0.1"), PercentageChange: new("100/3")}},
		{"zero by cancellation", result("-0.1", "0.10"), result("-3"),
			PeriodTotal{Column: "n", Before: new("0"), After: new("-3"), Difference: new("-3"), AbsoluteDifference: new("3"), UndefinedReason: "zero_baseline"}},
		{"both zero", result("0"), result("-0"),
			PeriodTotal{Column: "n", Before: new("0"), After: new("0"), Difference: new("0"), AbsoluteDifference: new("0"), UndefinedReason: "zero_baseline"}},
		{"NULL mixed", result("12", "NULL"), result("0"),
			PeriodTotal{Column: "n", BeforeNulls: 1, After: new("0"), UndefinedReason: "null_values"}},
		{"NULL only", result("0"), result("NULL", "NULL"),
			PeriodTotal{Column: "n", Before: new("0"), AfterNulls: 2, UndefinedReason: "null_values"}},
		{"empty", result(), result("5"),
			PeriodTotal{Column: "n", After: new("5"), UndefinedReason: "empty_period"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			comparison, err := ComparePeriods(t.Context(), tc.before, tc.after, []string{"id"}, []string{"n"}, []bool{false, false})
			if err != nil || len(comparison.Totals) != 1 || !reflect.DeepEqual(comparison.Totals[0], tc.want) {
				t.Fatal(comparison, err)
			}
		})
	}
	for _, invalid := range []string{"", "NULL text", "12.3x", "1/3", "1e1000", strings.Repeat("9", MaxNumberBytes+1)} {
		if _, err := ComparePeriods(t.Context(), result("1"), result(invalid), []string{"id"}, []string{"n"}, []bool{false, false}); err == nil || !strings.Contains(err.Error(), "after: expected a decimal") {
			t.Fatal(err)
		}
	}
}

func TestComparePeriodsProjection(t *testing.T) {
	before := &db.QueryResult{Columns: []string{"id", "amount", "hidden"}, Rows: [][]string{{"", "1", "secret"}, {"", "1", "secret"}}, Nulls: [][]bool{{true}, {false}}}
	after := &db.QueryResult{Columns: before.Columns, Rows: [][]string{{"", "1.00", ""}, {"", "1", ""}}, Nulls: [][]bool{{false, false, true}, {true, false, true}}}
	keys, values, hidden := []string{"id"}, []string{"amount"}, []bool{false, false, true}
	got, err := ComparePeriods(t.Context(), before, after, keys, values, hidden)
	// NULL and empty keys are distinct. Match exactly as diff does, including
	// numeric spellings, but changes in hidden fields have no effect.
	if err != nil || got.ChangedCount != 1 || got.UnchangedCount != 1 || *got.Totals[0].Difference != "0" {
		t.Fatal(err, got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ComparePeriods(ctx, before, after, keys, values, hidden); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	after.Columns = []string{"id", "hidden", "amount"}
	if _, err := ComparePeriods(t.Context(), before, after, keys, values, hidden); err == nil {
		t.Fatal("accepted a schema change under a positional mask")
	}
}
