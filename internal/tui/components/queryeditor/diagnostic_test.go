package queryeditor

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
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
