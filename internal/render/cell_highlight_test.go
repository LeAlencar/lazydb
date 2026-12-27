package render

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
)

func TestCellHighlightOnlyStylesVisibleSourceCell(t *testing.T) {
	g := NewGrid(&db.QueryResult{
		Columns: []string{"id", "note", "price"},
		Rows:    [][]string{{"1", "before", "3"}, {"2", "東京\nraw", "4"}},
	})
	g.Arrange([]Column{{Index: 2}, {Index: 0, Hidden: true}, {Index: 1}})
	g.Pin(1)
	for _, active := range []bool{false, true} {
		for _, cursor := range []int{0, 1} {
			window := func(g Grid) string { return g.window(48, 4, cursor, 1, active) }
			plain := window(g)
			marked := g
			marked.EditHighlight = &CellHighlight{Row: 1, Column: 1}
			styled := window(marked)
			if plain == styled || ansi.Strip(plain) != ansi.Strip(styled) ||
				strings.Split(plain, "\n")[1] != strings.Split(styled, "\n")[1] {
				t.Fatal("a mark must style its own cell without changing the text or layout")
			}
			marked.EditHighlight = &CellHighlight{Row: 1, Column: 0}
			if window(marked) != plain {
				t.Fatal("hidden column mark leaked onto another field")
			}
		}
	}
	if g.Data.Rows[1][1] != "東京\nraw" {
		t.Fatal("rendering changed the raw value")
	}
}
