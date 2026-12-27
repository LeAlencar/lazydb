package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

func scaleModel(t testing.TB) *Model {
	m := NewWithDSN(&config.Config{}, "synthetic")
	t.Cleanup(m.Close)
	m.reducedMotion, m.relatedPreview = true, false
	step(&m, tea.WindowSizeMsg{Width: 120, Height: 30})
	return &m
}

func catalogFixture(t testing.TB, count int) *Model {
	m := scaleModel(t)
	tables := make([]db.TableInfo, count)
	for i := range tables {
		tables[i] = db.TableInfo{Schema: "sales", Name: fmt.Sprintf("orders_%04d", i)}
	}
	m.sidebar.SetSchemas([]sidebar.SchemaEntry{{Name: "sales", Tables: tables}})
	step(m, controlKey('k'))
	last := tables[count-1].Name
	// Verify the last hit and warm the palette source before timing edits.
	typeText(m, last)
	if hits := m.matches(); len(hits) != 1 || hits[0].table.Table != last {
		t.Fatalf("expected one hit for %q, got %d", last, len(hits))
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if len(m.matches()) < 2 {
		t.Fatal("backspace did not broaden the search")
	}
	return m
}

func TestCatalogFixture(t *testing.T) {
	m := catalogFixture(t, 100)
	typeText(m, "9")
	if hits := m.matches(); len(hits) != 1 || hits[0].table.Table != "orders_0099" {
		t.Fatalf("unexpected matches: %v", hits)
	}
	if !strings.Contains(checkFrame(t, m, 120, 30), "sales.orders_0099") {
		t.Fatal("missing table in the palette")
	}
}

func BenchmarkCatalog10000(b *testing.B) {
	for _, name := range []string{"Filter", "FilterAndRender"} {
		b.Run(name, func(b *testing.B) {
			m := catalogFixture(b, 10_000)
			keys := [...]tea.KeyPressMsg{{Code: '9', Text: "9"}, {Code: tea.KeyBackspace}}
			i := 0
			b.ReportAllocs()
			for b.Loop() {
				step(m, keys[i%2])
				if name == "Filter" {
					m.matches()
				} else {
					frameSink = m.View().Content
				}
				i++
			}
		})
	}
}

func gridFixture(t testing.TB, columns int) *Model {
	m := scaleModel(t)
	data := &db.QueryResult{Columns: make([]string, columns), Rows: make([][]string, 32)}
	for c := range data.Columns {
		data.Columns[c] = fmt.Sprintf("field_%03d", c)
	}
	for r := range data.Rows {
		data.Rows[r] = make([]string, columns)
		for c := range data.Columns {
			data.Rows[r][c] = fmt.Sprintf("r%02dc%03d", r, c)
		}
	}
	m.focus(panelMain)
	m.tableview.SetLoading("sales", "orders")
	m.tableview.SetData(data)
	m.tableview.SetTotalRows(len(data.Rows))
	m.layout()
	// Make sure a horizontal key can scroll the last field into view.
	m.tableview.BrowseGrid().SetCursor(0, columns-2)
	step(m, tea.KeyPressMsg{Code: tea.KeyRight})
	if !strings.Contains(m.View().Content, data.Rows[0][columns-1]) {
		t.Fatal("missing final column")
	}
	m.tableview.BrowseGrid().SetCursor(0, 0)
	return m
}

func TestGridFixture(t *testing.T) {
	m := gridFixture(t, 24)
	for range 23 {
		step(m, tea.KeyPressMsg{Code: tea.KeyRight})
	}
	view := checkFrame(t, m, 120, 30)
	if !strings.Contains(view, "r00c023") || strings.Contains(view, "field_000") {
		t.Fatal("viewport did not follow the cursor to the last column")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyLeft})
	if col, ok := m.tableview.Column(); !ok || col != "field_022" {
		t.Fatalf("moving left selected %q", col)
	}
}

func BenchmarkGrid500(b *testing.B) {
	const columns = 500
	for _, name := range []string{"Move", "MoveAndRender"} {
		b.Run(name, func(b *testing.B) {
			m := gridFixture(b, columns)
			i := 0
			b.ReportAllocs()
			for b.Loop() {
				// Reverse at each edge so every key moves the cursor.
				code := tea.KeyRight
				if i/(columns-1)%2 == 1 {
					code = tea.KeyLeft
				}
				step(m, tea.KeyPressMsg{Code: code})
				if name == "MoveAndRender" {
					frameSink = m.View().Content
				}
				i++
			}
		})
	}
}
