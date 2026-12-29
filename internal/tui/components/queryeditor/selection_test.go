package queryeditor

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/render"
)

func TestSelectionScopes(t *testing.T) {
	for _, tc := range []struct {
		marked string
		want   []string
	}{
		{"SELECT '東京; (example)';\nSELECT sum(to|tal + 1) FROM orders;", []string{
			"total", "total + 1", "(total + 1)", "sum(total + 1)", "SELECT sum(total + 1)", "SELECT sum(total + 1) FROM orders;",
		}},
		{"SELECT sum(o.to|tal + 1) AS amount, city FROM orders o;", []string{
			"total", "o.total", "o.total + 1", "(o.total + 1)", "sum(o.total + 1)",
			"sum(o.total + 1) AS amount", "sum(o.total + 1) AS amount, city",
			"SELECT sum(o.total + 1) AS amount, city", "SELECT sum(o.total + 1) AS amount, city FROM orders o;",
		}},
		{"SELECT * FROM t WHERE id IN (SELECT id FROM u WHERE n BETWEEN 12.|50 AND 80 AND b);", []string{
			"12.50", "n BETWEEN 12.50 AND 80", "n BETWEEN 12.50 AND 80 AND b",
			"WHERE n BETWEEN 12.50 AND 80 AND b", "SELECT id FROM u WHERE n BETWEEN 12.50 AND 80 AND b",
			"(SELECT id FROM u WHERE n BETWEEN 12.50 AND 80 AND b)", "id IN (SELECT id FROM u WHERE n BETWEEN 12.50 AND 80 AND b)",
			"WHERE id IN (SELECT id FROM u WHERE n BETWEEN 12.50 AND 80 AND b)",
			"SELECT * FROM t WHERE id IN (SELECT id FROM u WHERE n BETWEEN 12.50 AND 80 AND b);",
		}},
		{"SELECT a, (ca|fe\u0301 +", []string{"cafe\u0301", "cafe\u0301 +", "(cafe\u0301 +", "a, (cafe\u0301 +", "SELECT a, (cafe\u0301 +"}},
		{"-- (fr|om; )\nSELECT 1; SELECT 2;", []string{"-- (from; )", "-- (from; )\nSELECT 1;"}},
		{"SELECT 1;|\nSELECT 2", []string{"SELECT 1;"}},
		{"SELECT 1;\n |\nSELECT 2", nil},
		{"SELECT 1;\n  |", []string{"SELECT 1;"}},
		{"SELECT 'unclosed; SELECT |2", nil},
		{"SELECT /* unfinished |) FROM", nil},
		{"SELECT " + strings.Repeat("(", 65) + "a|b" + strings.Repeat(")", 65), nil},
		{"CREATE TRIGGER log AFTER INSERT ON t BEGIN SELECT 1; SELECT |2; END;", nil},
		{"|", nil},
	} {
		before, after, _ := strings.Cut(tc.marked, "|")
		sql := before + after
		path := selectionRanges(sql, "sqlite", sqlRange{len(before), len(before)})
		var got []string
		for _, r := range path[1:] {
			got = append(got, sql[r.lo:r.hi])
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q\ngot  %q\nwant %q", tc.marked, got, tc.want)
		}
	}
}

func TestSelectionPreservesManualRangeAcrossStatements(t *testing.T) {
	m := setupModel()
	const sql = "SELECT 1; SELECT 2"
	const manual = "1; SELECT 2"
	m.SetQuery(sql)
	for range manual {
		m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	}
	m.ExpandSelection("sqlite")
	m.ShrinkSelection()
	if m.textarea.SelectedText() != manual || m.caretByte(sql) != len("SELECT ") || m.Running() {
		t.Fatal("selection crossed a statement boundary or lost the manual range")
	}
}

func TestSelectionDialectBoundaries(t *testing.T) {
	for _, tc := range []struct{ driver, token string }{
		{"sqlite", "'a''; FROM (東京, b)'"},
		{"postgres", "$q$); 東京 FROM (;$q$"},
		{"cockroachdb", `E'a\'b; 東京, )'`},
		{"duckdb", "$$東京; (SELECT 2)$$"},
		{"sqlserver", "[a]]; WHERE 東京]"},
		{"clickhouse", "`a; 東京, b`"},
		{"mysql", "`a``; 東京, b`"},
		{"mariadb", "# ) 東京; WHERE 1"},
		{"oracle", "q'[don't; 東京, )]'"},
		{"postgres", "/* outer /* ; */ 東京; */"},
		{"sqlite", "-- 東京; FROM ("},
	} {
		statement := "SELECT " + tc.token + "\n + 1 FROM t;"
		draft := statement + "\n" + statement + "\nSELECT 'open"
		start := len(statement) + 1
		at := start + strings.Index(statement, "東京")
		path := selectionRanges(draft, tc.driver, sqlRange{at, at})
		if len(path) < 3 || draft[path[1].lo:path[1].hi] != tc.token || path[len(path)-1] != (sqlRange{start, start + len(statement)}) {
			t.Errorf("%s %s: wrong token or statement %v", tc.driver, tc.token, path)
		}
	}
}

func TestSelectionExpansionAndHighlight(t *testing.T) {
	m := setupModel()
	m.SetSize(32, 12)
	const prefix = "SELECT '東京;';\n"
	const selected = "select  sum(売上 + 1)\nfrom orders;"
	const draft = prefix + selected + "\nSELECT 'unfinished"
	m.SetQuery(draft)
	m.setCursor(1, utf8.RuneCountInString("select  sum(売"))
	caret := m.caretByte(draft)
	ctx, _, _ := m.BeginCompletion(t.Context())
	steps := []string{"売上", "売上 + 1", "(売上 + 1)", "sum(売上 + 1)", "select  sum(売上 + 1)", selected}
	for _, want := range steps {
		m.ExpandSelection("sqlite")
		if got := m.textarea.SelectedText(); got != want || m.SQL() != draft || m.Running() || len(m.history) != 0 || ctx.Err() == nil {
			t.Fatalf("expand selected %q, want %q without execution or edits", got, want)
		}
	}
	m.ExpandSelection("sqlite")
	lines, _ := m.sqlWindow()
	plain, _ := render.EditorSQL(draft, m.width-1, m.textarea.Line(), m.textarea.Column())
	if !strings.Contains(ansi.Strip(m.View()), "F6 selection") || len(lines) != len(plain) {
		t.Fatal("missing selection hint or changed wrapping")
	}
	for i := range lines {
		if ansi.Strip(lines[i]) != ansi.Strip(plain[i]) || (lines[i] != plain[i]) != (i == 1 || i == 2) {
			t.Fatalf("wrong highlight on line %d: %q", i, lines[i])
		}
	}
	if edit, err := m.PreviewFormat("sqlite"); err != nil || !strings.HasPrefix(edit.SQL(), prefix) || m.textarea.SelectedText() != selected {
		t.Fatalf("format preview changed selection: %v", err)
	}
	if cmd := m.RunStatement("sqlite"); cmd == nil || cmd().(ExecuteQueryMsg).Query != selected {
		t.Fatal("F6 did not use the exact highlighted SQL")
	}
	m, _ = m.Update(QueryResultMsg{Result: sampleResult(), Query: selected})
	for i := len(steps) - 2; i >= 0; i-- {
		m.ShrinkSelection()
		if m.textarea.SelectedText() != steps[i] {
			t.Fatalf("shrink got %q, want %q", m.textarea.SelectedText(), steps[i])
		}
	}
	m.ShrinkSelection()
	m.ShrinkSelection()
	if m.textarea.HasSelection() || m.caretByte(draft) != caret || m.SQL() != draft || !m.focused || m.Results() == nil {
		t.Fatal("shrink lost original caret, focus, draft or result")
	}
}

func TestSelectionManualAndInvalidation(t *testing.T) {
	const sql = "SELECT total + 1 FROM orders;"
	for _, dir := range []rune{tea.KeyLeft, tea.KeyRight} {
		m := setupModel()
		m.SetQuery(sql)
		col := len("SELECT to")
		if dir == tea.KeyLeft {
			col++
		}
		m.setCursor(0, col)
		shift := tea.KeyPressMsg{Code: dir, Mod: tea.ModShift}
		m, _ = m.Update(shift)
		caret := m.caretByte(sql)
		m.ExpandSelection("sqlite")
		if m.textarea.SelectedText() != "total" {
			t.Fatalf("manual expansion: %q", m.textarea.SelectedText())
		}
		m.ShrinkSelection()
		if m.caretByte(sql) != caret || m.textarea.SelectedText() != "t" {
			t.Fatal("lost manual selection or its direction")
		}
		m.ExpandSelection("sqlite")
		m, _ = m.Update(shift)
		manual := m.textarea.SelectedText()
		m.ShrinkSelection()
		if m.textarea.SelectedText() != manual || m.scopes != nil {
			t.Fatal("shrink replaced a newer manual selection")
		}
	}
	for _, action := range []string{"type", "paste", "click", "replace", "history", "format"} {
		t.Run(action, func(t *testing.T) {
			m := setupModel()
			m.SetQuery(sql)
			m.setCursor(0, len("SELECT t"))
			m.ExpandSelection("sqlite")
			switch action {
			case "type":
				m, _ = m.Update(keyPress('x'))
			case "paste":
				m, _ = m.Update(tea.PasteMsg{Content: "別"})
			case "click":
				m.Click(6, 1)
			case "replace":
				m.ReplaceDraft(sql)
			case "history":
				m.history = []string{"SELECT 1"}
				m, _ = m.Update(ctrlKeyPress("ctrl+p"))
			case "format":
				for range 4 {
					m.ExpandSelection("sqlite")
				}
				edit, err := m.PreviewFormat("sqlite")
				if err != nil || m.ApplyFormat(edit) != nil {
					t.Fatalf("format: %v", err)
				}
			}
			draft, selection := m.SQL(), m.textarea.SelectedText()
			caret := m.caretByte(draft)
			m.ShrinkSelection()
			if m.scopes != nil || m.SQL() != draft || m.textarea.SelectedText() != selection || m.caretByte(draft) != caret {
				t.Fatal("reused a stale range")
			}
		})
	}
}

func TestSelectionScopeWithSimultaneousEdit(t *testing.T) {
	m := setupModel()
	const sql = "SELECT city, city"
	m.SetQuery(sql)
	m.ExpandSelection("sqlite")
	m.SelectNextOccurrence()
	if !m.MultiCursor() || m.scopes != nil {
		t.Fatal("multi-cursor editing kept a stale selection path")
	}
	m.ExpandSelection("sqlite")
	m.ShrinkSelection()
	if m.scopes != nil {
		t.Fatal("scope selection started during a simultaneous edit")
	}
	m.InsertSQL("id")
	m.ClearCursors()
	m.ShrinkSelection()
	if m.SQL() != "SELECT id, id" || m.textarea.HasSelection() {
		t.Fatal("old offsets affected the shorter draft")
	}
	m.undoEdit()
	if m.SQL() != sql || m.textarea.SelectedText() != "city" {
		t.Fatal("undo lost the structural selection")
	}
}
