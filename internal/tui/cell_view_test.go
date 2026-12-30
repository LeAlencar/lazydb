package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func TestCellViewDemo(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	const sql = `SELECT '{"city":"東京","city":"Lima"}' AS note, '<r><a>café</a></r>' AS doc, x'001bff41' AS bytes, NULL, '', 'NULL', zeroblob(4097)`
	key(":", controlKey('r'), tea.PasteMsg{Content: sql}, tea.KeyF5, controlKey('o'))
	result := m.queryeditor.Results()
	if result == nil || !m.queryeditor.Browsing() {
		t.Fatal("missing synthetic SQL results")
	}
	before := checkFrame(t, m, 32, 12)
	key("i/city", tea.KeyEnter, "n")
	checkCues(t, m, panelQuery, "Cell · JSON", "2/2", `"東京"`, `"Lima"`, "esc back")
	t.Log("\n" + checkFrame(t, m, 32, 12))
	key("t", tea.KeyEscape)
	if m.cell != nil || checkFrame(t, m, 32, 12) != before || m.queryeditor.Results() != result || m.queryeditor.SQL() != sql {
		t.Fatal("grid, focus or SQL changed")
	}
	for _, want := range []string{"<a>", "00 1b ff 41", "SQL NULL", `""`, `"NULL"`, "truncated · 4097 B"} {
		key("li")
		if frame := checkFrame(t, m, 32, 12); m.cell == nil || !strings.Contains(frame, want) {
			t.Fatalf("missing %q\n%s", want, frame)
		}
		key("q")
	}
	if !m.queryeditor.Browsing() || m.queryeditor.SQL() != sql || m.queryeditor.Results() != result || result.Truncated {
		t.Fatal("cell truncation affected source")
	}
}

func TestCellViewRecordAndFocus(t *testing.T) {
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	raw := strings.Repeat("line 東京 ", 120)
	data := &db.QueryResult{Columns: []string{"x", "x"}, Rows: [][]string{{"first", "second"}, {"third", raw}}}
	m.tableview.SetData(data)
	g := m.activeGrid()
	g.SetCursor(1, 1)
	g.Pin(1)
	key(tea.KeyEnter, "jj")
	before := checkFrame(t, m, 80, 24)
	key(controlKey('k'), "inspect cell", tea.KeyEnter)
	if m.cell == nil || !strings.Contains(checkFrame(t, m, 80, 24), "row 2  #2 x") {
		t.Fatal("palette did not select the original column")
	}
	// Expose any accidental related-row reads following a resize.
	m.preview = previewRequest{}
	for _, msg := range []tea.Msg{
		tea.KeyPressMsg{Code: tea.KeyEnd}, tea.KeyPressMsg{Code: tea.KeyPgUp},
		tea.WindowSizeMsg{Width: 32, Height: 12}, tea.KeyPressMsg{Code: 'e', Text: "e"},
		controlKey('k'), tea.KeyPressMsg{Code: 'y', Text: "y"}, tea.KeyPressMsg{Code: tea.KeyF5},
		tea.MouseWheelMsg{Button: tea.MouseWheelDown}, tea.KeyPressMsg{Code: tea.KeyEscape},
	} {
		if step(m, msg) != nil {
			t.Fatalf("viewer input scheduled work: %T", msg)
		}
	}
	if m.cell != nil || !g.Detail() || m.activePanel != panelMain || g.Pinned() != 1 || data.Rows[1][1] != raw || checkFrame(t, m, 80, 24) != before {
		t.Fatal("lost original record, viewport, data or focus")
	}
	key("i")
	m.tableview.SetData(&db.QueryResult{Columns: data.Columns, Rows: [][]string{{"other", "value"}}})
	checkFrame(t, m, 32, 12)
	if m.cell != nil {
		t.Fatal("replacement page kept old viewer")
	}
}

func TestCellViewMaskedReport(t *testing.T) {
	m, drive, _ := reportApp(t, `SELECT '{"secret":"value"}' AS email, 'original' AS email, x'ff01' AS tag`)
	reportProfiles(t, m)
	m.profileName = "first"
	pickReport(t, m, drive)
	reviewReport(t, m, "tag")
	drive(step(m, controlKey('y')))
	d := m.dialog
	if d == nil || d.report == nil || d.report.stage != reportSample {
		t.Fatal("missing masked sample")
	}
	for col := range 3 {
		d.report.sample.SetCursor(0, col)
		before := checkFrame(t, m, 32, 12)
		typeText(m, "i")
		view := checkFrame(t, m, 32, 12)
		if m.cell == nil || !strings.Contains(view, "[REDACTED]") || strings.Contains(view, "secret") || strings.Contains(view, "original") || strings.Contains(view, "ff 01") {
			t.Fatal(view)
		}
		typeText(m, "et")
		step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
		if m.cell != nil || m.dialog != d || before != checkFrame(t, m, 32, 12) {
			t.Fatal("masked preview changed")
		}
	}
}

func TestCellViewProgressiveCancellation(t *testing.T) {
	m, _ := demoApp(t)
	typeText(m, ":")
	run := startSQL(t, m, "SELECT 'old'")
	next := step(m, run())
	delayed := next()
	step(m, controlKey('o'))
	typeText(m, "i")
	if frame := checkFrame(t, m, 32, 12); m.cell == nil || !strings.Contains(frame, "partial") || !strings.Contains(frame, "ctrl+x cancel") {
		t.Fatal(frame)
	}
	step(m, controlKey('x'))
	if step(m, delayed) != nil || m.cell != nil || m.queryeditor.Browsing() || m.cancelQuery != nil || m.queryeditor.Results() != nil {
		t.Fatal("cancelled result retained the viewer or accepted a late batch")
	}
}
