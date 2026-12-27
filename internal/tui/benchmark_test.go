package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

func benchRows(n int) *db.QueryResult {
	d := &db.QueryResult{Columns: []string{"id", "customer", "city", "currency", "total", "status", "created_at", "email", "region", "products", "freight", "channel"}, Numeric: []bool{true, false, false, false, true, false, false, false, false, true, true, false}}
	for i := 0; i < n; i++ {
		d.Rows = append(d.Rows, []string{fmt.Sprint(1001 + i), "João", "Belém", "BRL", "154.25", "paid", "2026-12-26", "user@example.org", "Brazil", "12", "22.00", "online"})
	}
	return d
}

var frameSink string

// Measure a key press and a full View with both grids populated, excluding database and terminal I/O.
func BenchmarkMoveAndRender(b *testing.B) {
	for _, tc := range []struct{ w, h, rep int }{{80, 24, 1}, {144, 44, 1}, {144, 44, 100}} {
		b.Run(fmt.Sprintf("%dx%d_SQL%d", tc.w, tc.h, tc.rep*3), func(b *testing.B) {
			m := NewWithDSN(&config.Config{}, "synthetic")
			defer m.Close()
			m.showQuery = true
			m.focus(panelMain)
			step(&m, tea.WindowSizeMsg{Width: tc.w, Height: tc.h})
			m.sidebar.SetSchemas([]sidebar.SchemaEntry{{Name: "public", Tables: []db.TableInfo{{Name: "customers"}, {Name: "orders"}}}})
			m.sidebar.SelectTable("public", "orders")
			m.tableview.SetLoading("public", "orders")
			m.tableview.SetData(benchRows(200))
			m.tableview.SetTotalRows(50000)
			m.queryeditor.SetQuery(strings.TrimSpace(strings.Repeat(db.DemoQuery+"\n", tc.rep)))
			m.queryeditor.SetTarget("SQLite / demo")
			m.queryeditor, _ = m.queryeditor.Update(queryeditor.QueryResultMsg{Result: benchRows(1000)})
			m.layout()
			frameSink = m.View().Content
			if strings.Count(frameSink, "\n")+1 != tc.h || !strings.Contains(frameSink, "SELECT") {
				b.Fatal("bad fixture")
			}
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				code := tea.KeyDown
				if (i/160)%2 == 1 {
					code = tea.KeyUp
				}
				step(&m, tea.KeyPressMsg{Code: code})
				frameSink = m.View().Content
				i++
			}
		})
	}
}

// Exercise input and repaint while the next database batch is outstanding.
func BenchmarkProgressiveBrowse(b *testing.B) {
	m := NewWithDSN(&config.Config{}, "synthetic")
	defer m.Close()
	m.showQuery = true
	m.focus(panelQuery)
	step(&m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m.queryeditor.SetQuery("SELECT * FROM orders")
	m.queryeditor.AddBatch(m.queryeditor.SQL(), render.NewGrid(benchRows(900)), true)
	step(&m, controlKey('o'))
	if !m.queryeditor.Browsing() || !strings.Contains(m.View().Content, "partial") {
		b.Fatal("missing partial rows")
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		code := tea.KeyDown
		if i/800%2 == 1 {
			code = tea.KeyUp
		}
		step(&m, tea.KeyPressMsg{Code: code})
		frameSink = m.View().Content
		i++
	}
}
