package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
)

func profileCommand(t *testing.T, m *Model, term string) {
	t.Helper()
	step(m, controlKey('k'))
	typeText(m, term)
	if hits := m.matches(); len(hits) == 0 || hits[0].action != "column-profile" {
		t.Fatalf("no profile command for %q: %v", term, hits)
	}
	if cmd := step(m, tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || m.picker != nil || m.dialog == nil || m.dialog.profile == nil {
		t.Fatal("expected a local column profile without a command")
	}
}

func TestColumnProfileSQL(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, ":")
	dispatch(startSQL(t, m, `SELECT 7 AS dup, CASE id
		WHEN 101 THEN '9007199254740993.10' WHEN 102 THEN '-9007199254740993'
		WHEN 103 THEN '.90' WHEN 104 THEN CAST('9999' AS BLOB)
		WHEN 105 THEN NULL WHEN 106 THEN '' ELSE 'NULL' END AS dup
		FROM orders ORDER BY id`))
	const draft = "SELECT 'unsent 東京'"
	m.queryeditor.SetQuery(draft)
	step(m, controlKey('o'))
	g := m.columnGrid()
	g.Arrange([]render.Column{{Index: 1}, {Index: 0, Hidden: true}})
	g.SetCursor(2, 1)
	data := g.Data
	if !data.IsBinary(3, 1) {
		t.Fatal("expected a numeric-looking BLOB")
	}
	profileCommand(t, m, "profile")
	view := checkFrame(t, m, 80, 28)
	plain := strings.Join(strings.Fields(view), " ")
	for _, want := range []string{"Column profile #2 dup", "SQL results", "7 rows loaded",
		"NULL 1", "Empty 1", "Binary 1", "Distinct 5", "Numeric 3", "Text 1",
		"Min -9007199254740993", "Max 9007199254740993.1", "Sum 1", "Mean 1/3",
		`1 "9007199254740993.10"`, `1 ""`, `1 "NULL"`} {
		if !strings.Contains(plain, want) {
			t.Fatalf("missing %q\n%s", want, view)
		}
	}
	if strings.Contains(strings.Join(m.dialog.lines, "\n"), "9999") {
		t.Fatal("binary data escaped into the distribution")
	}
	for _, msg := range []tea.Msg{tea.PasteMsg{Content: "replace"}, tea.KeyPressMsg{Code: tea.KeyF5}, controlKey('o'), tea.KeyPressMsg{Code: tea.KeyTab}} {
		if step(m, msg) != nil || m.dialog == nil {
			t.Fatal("profile input escaped to the editor")
		}
	}
	checkFrame(t, m, 32, 12)
	step(m, tea.KeyPressMsg{Code: tea.KeyEnd})
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, `"NULL"`) || !strings.Contains(view, "7 rows loaded") {
		t.Fatal(view)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if current, row, col := m.queryeditor.SelectedCell(); m.dialog != nil || current != data || row != 2 || col != 1 ||
		m.activePanel != panelQuery || !m.queryeditor.Browsing() || m.queryeditor.SQL() != draft ||
		m.columnGrid().ColumnPosition(1) != 0 || data.Rows[2][1] != ".90" || m.cancelQuery != nil {
		t.Fatal("lost SQL result, cursor, projection, focus, draft or raw value")
	}
}

func TestColumnProfileProgressAndCancellation(t *testing.T) {
	m, _ := demoApp(t)
	typeText(m, ":")
	const sql = `WITH RECURSIVE seq(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM seq WHERE i<1001) SELECT i FROM seq`
	next := step(m, startSQL(t, m, sql)())
	step(m, controlKey('o'))
	profileCommand(t, m, "stats")
	if v := checkFrame(t, m, 32, 12); !strings.Contains(v, "partial") || !strings.Contains(v, "1 row loaded") ||
		!strings.Contains(v, "^X cancel") || m.queryeditor.Results() != nil {
		t.Fatal(v)
	}
	for next != nil {
		next = step(m, next())
	}
	view := checkFrame(t, m, 32, 12)
	if !strings.Contains(view, "truncated") || !strings.Contains(view, "1000 rows loaded") || strings.Contains(view, "partial") {
		t.Fatal(view)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEnd})
	if v := checkFrame(t, m, 32, 12); !strings.Contains(v, "990  Other") || !strings.Contains(v, "truncated") {
		t.Fatal(v)
	}
	step(m, tea.KeyPressMsg{Code: 'q'})
	if m.dialog != nil || !m.queryeditor.Browsing() || m.queryeditor.SQL() != sql {
		t.Fatal("q should only close the profile")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	next = step(m, startSQL(t, m, "SELECT 1")())
	step(m, controlKey('o'))
	profileCommand(t, m, "stats")
	step(m, controlKey('x'))
	step(m, next())
	if m.dialog != nil || m.cancelQuery != nil || m.queryeditor.Results() != nil {
		t.Fatal("cancelled results remained in the profile")
	}
}

func TestColumnProfileEmptyAndText(t *testing.T) {
	m := testApp(t)
	m.showQuery = true
	m.focus(panelQuery)
	m.snapLayout()
	for _, rows := range [][][]string{nil, {{"東京"}, {"東京"}, {" "}}} {
		data := &db.QueryResult{Columns: []string{"value"}, Rows: rows}
		m.queryeditor.AddBatch("SELECT value", render.NewGrid(data), false)
		step(&m, controlKey('o'))
		profileCommand(t, &m, "distribution")
		v := checkFrame(t, &m, 80, 24)
		if len(rows) == 0 {
			if !strings.Contains(v, "No rows loaded") || !strings.Contains(v, "0 rows loaded") {
				t.Fatal(v)
			}
		} else if !strings.Contains(v, `2  "東京"`) || !strings.Contains(v, `1  " "`) || strings.Contains(v, "Mean") {
			t.Fatal(v)
		}
		step(&m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if m.dialog != nil || !m.queryeditor.Browsing() {
			t.Fatal("enter did not return to the result")
		}
	}
}
