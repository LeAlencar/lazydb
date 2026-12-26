package grid

import (
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestCellNavigationAndDetail(t *testing.T) {
	g := New(&db.QueryResult{Columns: []string{"id", "name"}, Rows: [][]string{{"1", "a"}, {"2", "b"}, {"3", "São Paulo"}}})
	g.Key("G", 12, 4)
	g.Key("l", 12, 4)
	value, ok := g.Selected()
	if !ok || value != "São Paulo" {
		t.Fatalf("cell %q", value)
	}
	g.Key("enter", 30, 5)
	if !strings.Contains(g.View(30, 5), "São Paulo") {
		t.Fatal("full value missing from record")
	}
	g.Key("enter", 30, 5)
	g.Key("h", 30, 5)
	value, _ = g.Selected()
	if value != "3" {
		t.Fatal("row and column selection were not independent")
	}
}
