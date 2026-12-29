package receipts

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lealencar/lazydb/internal/export"
)

func TestTrendWindowAndRetention(t *testing.T) {
	_, dir := fixture(t)
	file := filepath.Join(dir, "synthetic")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	tag := func(n byte) []byte { return bytes.Repeat([]byte{n}, 32) }
	add := func(delivery byte, count, keep int, truncated bool) {
		t.Helper()
		meta := &export.Metadata{Scope: "query_result", Completeness: "complete", MaskedColumns: []int{}}
		if truncated {
			meta.Completeness = "incomplete"
			meta.OutputTruncated = true
		}
		s := export.Summary{RowCount: count, Truncated: truncated, Files: []string{file}, Metadata: meta}
		p := &Provenance{Owner: tag(1), Scope: tag(2), Delivery: tag(delivery)}
		if err := Save(t.Context(), keep, "reader", false, "orders", s, map[string]string{file: "csv"}, p); err != nil {
			t.Fatal(err)
		}
	}
	opts := TrendOptions{Window: 3, WarnPercent: 25}
	trend := func() Trend {
		t.Helper()
		got, err := Compare(t.Context(), "reader", "orders", tag(1), opts)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := trend(); got.Status != "no_history" || got.Current != nil || got.Baseline == nil || got.Warning {
		t.Fatal(got)
	}
	for i, count := range []int{900, 11, 10, 12, 13} {
		add(byte(i), count, 20, false)
	}
	add(5, 11, 20, true)
	if got := trend(); got.Status != "incomplete" || got.Current.RowCount != 11 || got.Previous != nil || got.Warning {
		t.Fatal(got)
	}
	// The latest attempt supersedes the earlier successful delivery #5.
	add(4, 10, 20, true)
	add(6, 9, 20, false)
	got := trend()
	if got.Status != "compared" || !got.Warning || !got.Previous.Warning || got.Median.Warning ||
		got.Previous.ReferenceRows != 12 || *got.Previous.DeltaPercent != -25 || got.Median.ReferenceRows != 11 ||
		len(got.Baseline) != 3 || got.Baseline[2].RowCount != 11 || got.Excluded.Incomplete != 2 || got.Excluded.Retries != 1 {
		t.Fatalf("window or inclusive threshold: %+v", got)
	}
	opts.Window = 4
	if got := trend(); got.Median.ReferenceRows != 11.5 || got.Median.DeltaRows != -2.5 {
		t.Fatal(got.Median)
	}
	add(7, 0, 2, false)
	if got := trend(); got.Status != "insufficient_history" || len(got.Baseline) != 1 || *got.Previous.DeltaPercent != -100 ||
		!got.Warning || got.Median != nil {
		t.Fatal(got)
	}
	add(8, 1, 2, false)
	if got := trend(); got.Warning || got.Previous.DeltaPercent != nil || got.Previous.DeltaRows != 1 {
		t.Fatal(got)
	}
	opts.WarnRows = 1
	if got := trend(); !got.Warning {
		t.Fatal("missed absolute threshold from zero")
	}
	add(9, 1, 1, false)
	if got := trend(); got.Status != "insufficient_history" || got.Previous != nil || got.Warning {
		t.Fatal(got)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if got := trend(); got.Current.ID != 11 {
		t.Fatal("missing report changed trend")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Compare(ctx, "reader", "orders", tag(1), opts); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestTrendZeroAndDisabledThresholds(t *testing.T) {
	opts := TrendOptions{WarnPercent: 25, WarnRows: 1}
	if c := opts.change(0, 0, 0); c.DeltaRows != 0 || c.DeltaPercent != nil || c.Warning {
		t.Fatal(c)
	}
	if c := (TrendOptions{}).change(100, 1, 1); c.Warning || *c.DeltaPercent != 9900 {
		t.Fatal(c)
	}
}
