package receipts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/lealencar/lazydb/internal/export"
)

func TestDeliveryHistoryConcurrent(t *testing.T) {
	path, _ := fixture(t)
	ctx := t.Context()
	d := Delivery{Source: "mcp", Profile: "reader", Report: "orders", Formats: []string{"csv", "html"}, RowCount: 2,
		Metadata: export.Metadata{Scope: "query_result", Completeness: "incomplete", OutputTruncated: true, MaskedColumns: []int{0, 2}}}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range 12 {
		wg.Go(func() {
			<-start
			if err := d.Save(ctx, 20, fmt.Sprintf("private_id_%d", i%3)); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	list := func(count int) {
		t.Helper()
		page, err := List(ctx, Filter{Limit: 20})
		if err != nil || len(page.Receipts) != count {
			t.Fatal(err, page)
		}
		for _, e := range page.Receipts {
			if e.Time.IsZero() || e.HasPaths() || e.Files[0].Status != "not_recorded" {
				t.Fatal(e)
			}
			if _, err := e.Reveal(ctx); !errors.Is(err, ErrNoPaths) {
				t.Fatal(err)
			}
		}
	}
	list(3)
	d.Profile = "other"
	if err := d.Save(ctx, 20, "private_id_0"); err != nil {
		t.Fatal(err)
	}
	list(4)
	d.Source = "tui"
	if err := d.Save(ctx, 2, "private_id_0"); err != nil {
		t.Fatal(err)
	}
	list(2)
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, []byte("private_id_")) || bytes.Contains(raw, []byte(`"path"`)) || bytes.Contains(raw, []byte(`"files"`)) {
		t.Fatal("private file or identifier in history", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if !errors.Is(d.Save(cancelled, 2, "id"), context.Canceled) {
		t.Fatal("cancelled write accepted")
	}
	d.Formats = []string{"private/path"}
	if d.Save(ctx, 2, "id") == nil {
		t.Fatal("accepted path as format")
	}
	if n, err := Clear(ctx); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	list(0)
}

func TestDeliveryHistoryLegacy(t *testing.T) {
	_, dir := fixture(t)
	ctx := t.Context()
	path := filepath.Join(dir, "private.csv")
	db, err := open(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, "INSERT INTO receipts(data) VALUES (?)", []byte(fmt.Sprintf(`{"time":"2025-01-01T00:00:00Z","target":"saved","profile":"reader","report":"orders","row_count":3,"truncated":false,"metadata":{"scope":"query_result","completeness":"complete","output_truncated":false,"masked_columns":[]},"files":[{"format":"csv","path":%q}]}`, path)))
	if err != nil || db.Close() != nil {
		t.Fatal(err)
	}
	d := Delivery{Source: "tui", Profile: "reader", Report: "orders", Formats: []string{"html"}, Metadata: export.Metadata{Scope: "query_result", Completeness: "complete", MaskedColumns: []int{}}}
	if err := d.Save(ctx, 2, "private"); err != nil {
		t.Fatal(err)
	}
	page, err := List(ctx, Filter{Limit: 1, Source: "cli", Verification: "unchecked"})
	if err != nil || len(page.Receipts) != 1 || !page.Receipts[0].HasPaths() || page.Receipts[0].Files[0].Status != "missing" {
		t.Fatal(page, err)
	}
	if paths, err := page.Receipts[0].Reveal(ctx); err != nil || paths.Files[0].Path != path {
		t.Fatal(paths, err)
	}
	entries, err := ForTarget(ctx, "reader", false)
	if err != nil || len(entries) != 2 || entries[0].HasPaths() || entries[0].Source != "tui" {
		t.Fatal(entries, err)
	}
}
