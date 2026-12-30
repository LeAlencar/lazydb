package queryeditor

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestDiagnosticStatementCursor(t *testing.T) {
	const draft = "SELECT '東京';\n  SELECT '😀', x;"
	m := setupModel()
	m.SetQuery(draft)
	msg := m.RunStatement("postgres")().(ExecuteQueryMsg)
	if msg.Query != "SELECT '😀', x;" || !m.TakeRun(msg) {
		t.Fatalf("wrong statement %q", msg.Query)
	}
	m, _ = m.Update(QueryErrMsg{Query: msg.Query, Err: &pgconn.PgError{Code: "42703", Position: 13, Message: "private\x1b[2J", Hint: "private"}})
	if m.SQL() != draft || m.textarea.Line() != 1 || m.textarea.Column() != 14 || !m.focused ||
		strings.Contains(m.err, "private") || !strings.Contains(m.err, "line 2, column 15") {
		t.Fatal(m.err)
	}
}

func TestDiagnosticPreservesCursor(t *testing.T) {
	for _, name := range []string{"selection", "edit", "cursor", "blur", "duplicate", "past end", "cancelled"} {
		t.Run(name, func(t *testing.T) {
			m := setupModel()
			m.SetQuery("SELECT 1;\nSELECT 1;")
			if name == "selection" {
				m.SetQuery("SELECT 2;\nSELECT 1;")
				for range len("SELECT 1;") {
					m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
				}
			}
			var msg ExecuteQueryMsg
			if name == "duplicate" || name == "selection" {
				msg = m.RunStatement("postgres")().(ExecuteQueryMsg)
			} else {
				msg = m.Run()().(ExecuteQueryMsg)
			}
			pg := &pgconn.PgError{Code: "42601", Position: 1}
			switch name {
			case "edit":
				m.InsertSQL(" -- changed")
			case "cursor":
				m.setCursor(1, 4)
			case "blur":
				m.SetFocused(false)
			case "past end":
				pg.Position = 999
			case "cancelled":
				pg.Code = "57014"
			}
			sql, selected, caret, focused := m.SQL(), m.textarea.SelectedText(), m.caretByte(m.SQL()), m.focused
			m, _ = m.Update(QueryErrMsg{Query: msg.Query, Err: pg})
			if m.SQL() != sql || m.textarea.SelectedText() != selected || m.caretByte(sql) != caret || m.focused != focused {
				t.Fatal("diagnostic moved the cursor or changed the draft, selection or focus")
			}
			if (name == "past end" || name == "cancelled") && strings.Contains(m.err, "column") {
				t.Fatal("displayed an untrusted position")
			}
		})
	}
}

func TestDiagnosticSelectionMarker(t *testing.T) {
	const stmt = "SELECT '東京😀', missing;"
	const selected = "  " + stmt + "  "
	const draft = stmt + "\n" + selected
	m := setupModel()
	m.SetQuery(draft)
	for range []rune(selected) {
		m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	}
	msg := m.RunStatement("postgres")().(ExecuteQueryMsg)
	if msg.Query != stmt || !m.TakeRun(msg) {
		t.Fatal("wrong selected statement")
	}
	m, _ = m.Update(QueryErrMsg{Query: stmt, Err: &pgconn.PgError{Code: "42703", Position: 15, Message: "private", Hint: "secret"}})
	if m.marker.Line != 2 || m.marker.Column != 17 || !m.CanJumpToError() {
		t.Fatalf("misplaced marker: %+v", m.marker)
	}
	for _, width := range []int{32, 80, 120} {
		m.SetSize(width, 30)
		m.JumpToError()
		view := ansi.Strip(m.View())
		if strings.Contains(view, "private") || strings.Contains(view, "secret") || !strings.Contains(view, "alt+e jump") {
			t.Fatal(view)
		}
		x, y := screenCell(t, m, "^")
		row := strings.Split(view, "\n")[y-1]
		if before, _, ok := strings.Cut(row, "missing"); !ok || ansi.StringWidth(before) != x || m.textarea.SelectedText() != selected || m.SQL() != draft {
			t.Fatalf("marker/selection at width %d:\n%s", width, view)
		}
	}
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	m.JumpToError()
	if m.textarea.Line() != 1 || m.textarea.Column() != 16 || m.HasSelection() || m.Running() {
		t.Fatal("jump did not follow the selected statement")
	}
	m, _ = m.Update(keyPress('x'))
	if m.CanJumpToError() || m.err != "" || strings.Contains(m.View(), "^") {
		t.Fatal("typing retained the diagnostic")
	}
}

func TestDiagnosticMarkerLifetime(t *testing.T) {
	for _, action := range []string{"edit and restore", "wrong query", "no position", "internal", "rerun", "replace", "paste", "history", "clear", "completion"} {
		t.Run(action, func(t *testing.T) {
			m := setupModel()
			const draft = "  SELECT 1; SELECT 1;"
			m.SetQuery(draft)
			msg := m.RunStatement("postgres")().(ExecuteQueryMsg)
			pg := &pgconn.PgError{Code: "42601", Position: 1, Message: "private line 1 column 1"}
			switch action {
			case "edit and restore":
				m, _ = m.Update(keyPress('!'))
				m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
				if m.SQL() != draft {
					t.Fatal("failed to restore draft")
				}
			case "wrong query":
				msg.Query = "SELECT"
			case "no position":
				pg.Position = 0
			case "internal":
				pg.Position, pg.InternalPosition = 0, 3
			case "completion":
				m.BeginCompletion(t.Context())
			}
			m, _ = m.Update(QueryErrMsg{Query: msg.Query, Err: pg})
			if strings.Contains(m.err, "private") {
				t.Fatal(m.err)
			}
			switch action {
			case "edit and restore", "wrong query":
				if !strings.Contains(m.err, "statement line 1") || m.CanJumpToError() {
					t.Fatal(m.err)
				}
				return
			case "no position", "internal":
				if m.CanJumpToError() || strings.Contains(m.err, "column") || !strings.Contains(m.err, "Hint:") {
					t.Fatal(m.err)
				}
				return
			}
			if m.marker.Column != 13 || m.textarea.Column() != len(draft) || !m.CanJumpToError() {
				t.Fatalf("repeated statement: %+v", m.marker)
			}
			switch action {
			case "rerun":
				m.Run()
			case "replace":
				m.ReplaceDraft(draft)
			case "paste":
				m, _ = m.Update(tea.PasteMsg{Content: "!"})
			case "history":
				m, _ = m.Update(ctrlKeyPress("ctrl+p"))
			case "clear":
				m.ClearResults()
			case "completion":
				if !m.Completing() {
					t.Fatal("error dismissed completion")
				}
				m.DismissCompletion()
				m.InsertSQL("x")
			}
			if m.CanJumpToError() || m.err != "" {
				t.Fatal("stale diagnostic", m.err)
			}
		})
	}
}
