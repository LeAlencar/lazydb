package objectsearch

import (
	"fmt"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

// Force repeated top-100 reductions before the last table wins on an exact hit.
func BenchmarkFind10000Tables(b *testing.B) {
	c := &catalog{tables: make([]db.TableInfo, 10_000)}
	for i := range c.tables {
		c.tables[i] = db.TableInfo{Schema: "sales", Name: fmt.Sprintf("orders_%04d", i)}
	}
	c.tables[len(c.tables)-1].Name = "orders"
	want := Match{Kind: "table", Schema: "sales", Table: "orders", Name: "orders"}
	b.ReportAllocs()
	for b.Loop() {
		got, err := Find(b.Context(), c, "", "orders", 100)
		if err != nil || !got.Partial || !got.Truncated || len(got.Matches) != 100 || got.Matches[0] != want {
			b.Fatalf("expected late exact match in top 100, got %d hits, err=%v", len(got.Matches), err)
		}
	}
}
