package export

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestMaskDoesNotMutateResult(t *testing.T) {
	src := &db.QueryResult{
		Columns:   []string{"id", "Número", " NÚMERO ", "número"},
		Rows:      [][]string{{"7", "0123", "", "private"}, {"8", "456", "literal", "NULL"}},
		Nulls:     [][]bool{{false, false, false, true}},
		Numeric:   []bool{true, true, false, false},
		Truncated: true,
	}
	mask, err := ParseMask([]string{" número "})
	if err != nil {
		t.Fatal(err)
	}
	got, err := mask.Apply(src)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Rows[0], []string{"7", redacted, redacted, ""}) || !got.IsNull(0, 3) ||
		!slices.Equal(got.Rows[1], []string{"8", redacted, redacted, redacted}) || !got.Truncated ||
		!slices.Equal(got.Numeric, []bool{true, false, false, false}) {
		t.Fatalf("mask lost result metadata: %+v", got)
	}
	if !src.Numeric[1] || !slices.Equal(src.Rows[0], []string{"7", "0123", "", "private"}) || src.Rows[1][3] != "NULL" {
		t.Fatal("mask changed its input")
	}
}

func TestMaskedReportBatches(t *testing.T) {
	mask, err := ParseMask([]string{"token"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	opts := Options{Mask: mask, CSV: filepath.Join(dir, "orders.csv"), HTML: filepath.Join(dir, "orders.html")}
	result, err := Report(t.Context(), demoBackend(t), manyRows, opts)
	if err != nil || result.RowCount != 1025 || result.Truncated || result.Metadata == nil ||
		!slices.Equal(result.Metadata.MaskedColumns, []int{1}) || result.Metadata.Completeness != "complete" {
		t.Fatal(result, err)
	}
	for _, path := range result.Files {
		if strings.Count(readReport(t, path), redacted) != result.RowCount {
			t.Fatal("missed masked rows", path)
		}
	}
}

func TestMaskChecksEachBatchAndCleansUp(t *testing.T) {
	mask, err := ParseMask([]string{"contact,email"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	opts := Options{CSV: filepath.Join(dir, "orders.csv"), HTML: filepath.Join(dir, "orders.html"), Mask: mask}
	b := demoBackend(t)
	if _, err := Report(t.Context(), b, "SELECT 1 AS contact WHERE 0", opts); err == nil {
		t.Fatal("ignored unmatched name on empty result")
	}
	got, err := writeReport(context.Background(), opts, Metadata{Scope: queryResult}, func(consume func(*db.QueryResult) error) (bool, error) {
		if err := consume(&db.QueryResult{Columns: []string{"contact", "email"}, Rows: [][]string{{"private", "private"}}}); err != nil {
			t.Fatal(err)
		}
		return false, consume(&db.QueryResult{Columns: []string{"contact", "other"}, Rows: [][]string{{"private", "private"}}})
	})
	if err == nil || strings.Contains(err.Error(), "private") || len(got.Files) > 0 || got.RowCount != 0 || got.Metadata != nil {
		t.Fatal("incomplete cleanup", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) > 0 {
		t.Fatal("left partial files", files, err)
	}
}
