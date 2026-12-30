package export

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestQueryBudgetWireBoundaries(t *testing.T) {
	// Cross both a row_count digit change and an estimated_tokens digit
	// change. Include characters whose JSON representation is much longer.
	src := &db.QueryResult{Columns: []string{"東京\n", "東京\n", "<&>"}}
	for i := range 12 {
		src.Rows = append(src.Rows, []string{"NULL", "", strings.Repeat("\"\\\t<&>\u2028", i%4+1)})
		src.Nulls = append(src.Nulls, []bool{i%2 == 0, false, false})
	}
	for _, hard := range []bool{false, true} {
		for _, truncated := range []bool{false, true} {
			src.Truncated = truncated
			last := -1
			for limit := 1; limit <= 1500; limit++ {
				b := QueryBudget{Tokens: limit, Newline: true}
				if hard {
					b = QueryBudget{Tokens: 3000, MaxBytes: limit}
				}
				got, err := b.Fit(t.Context(), src)
				if err == ErrQueryBudget && last == -1 {
					continue
				}
				if err != nil || got.RowCount < last || got.RowCount > last+1 {
					t.Fatalf("limit %d: last count %d, got %d, err %v", limit, last, got.RowCount, err)
				}
				data, err := json.Marshal(got)
				size := len(data)
				if b.Newline {
					size++
				}
				if err != nil || size != got.Estimated || got.Budget != limit || size > limit || got.NextPageToken != "" ||
					got.RowCount != len(got.Rows) || got.Rows == nil || !reflect.DeepEqual(got.Columns, src.Columns) {
					t.Fatalf("limit %d, size %d: %s, %v", limit, size, data, err)
				}
				if got.RowCount != last && size != limit {
					t.Fatalf("missed an exact fit at %d, returned %d rows at %d", size, got.RowCount, limit)
				}
				last = got.RowCount
				want := "none"
				switch {
				case last < len(src.Rows) && hard:
					want = "bytes"
				case last < len(src.Rows):
					want = "budget"
				case truncated:
					want = "rows"
				}
				if got.LimitedBy != want || got.Truncated != (want != "none") {
					t.Fatalf("limit %d: wanted %s, got %s", limit, want, data)
				}
				for i, row := range got.Rows {
					if !reflect.DeepEqual(row, jsonRow(src, i)) {
						t.Fatalf("limit %d changed row %d", limit, i)
					}
				}
			}
			if last != len(src.Rows) {
				t.Fatalf("never fit the last row, got %d", last)
			}
		}
	}
}

func TestQueryBudgetOversizedCells(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	b := QueryBudget{Tokens: 200, Newline: true}
	src := &db.QueryResult{Columns: []string{"x"}}
	for _, text := range []string{strings.Repeat("&", 100), strings.Repeat("x", 1<<21)} {
		src.Rows = [][]string{{text}, {"small"}}
		got, err := b.Fit(ctx, src)
		if err != nil || !got.Truncated || got.RowCount != 0 || len(got.Rows) != 0 || got.LimitedBy != "budget" {
			t.Fatal("oversized first row was skipped or cut", err)
		}
	}
	src.Columns = []string{strings.Repeat("界", 100)}
	if _, err := b.Fit(ctx, src); err != ErrQueryBudget {
		t.Fatal("oversized columns", err)
	}
	cancel()
	if _, err := b.Fit(ctx, src); err != context.Canceled {
		t.Fatal("expected cancellation", err)
	}
}
