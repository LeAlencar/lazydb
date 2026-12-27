package cli

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
)

func renderPress(m *renderView, code rune) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: code})
	return cmd
}

func TestRenderViewSearch(t *testing.T) {
	m := newRenderView(&db.QueryResult{
		Columns: []string{"id", "city", "city"},
		Rows:    [][]string{{"1", "Belém", "BELÉM"}, {"2", "Tokyo", "Belém"}, {"3", "Recife", ""}},
	}, "json")
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	pos := func(r, c int) {
		t.Helper()
		if row, col := m.grid.Cursor(); row != r || col != c {
			t.Fatalf("want %d,%d, got %d,%d", r, c, row, col)
		}
	}
	renderPress(m, '/')
	m.Update(tea.PasteMsg{Content: "belém"})
	renderPress(m, tea.KeyEnter)
	pos(0, 1)
	if len(m.matches) != 3 || !strings.Contains(ansi.Strip(m.View().Content), "1/3") {
		t.Fatal(m.matches, m.View().Content)
	}
	renderPress(m, 'P')
	renderPress(m, 'n')
	pos(0, 2)
	renderPress(m, 'n')
	pos(1, 2)
	renderPress(m, 'n')
	pos(0, 1)
	renderPress(m, 'N')
	pos(1, 2)
	renderPress(m, 'j')
	renderPress(m, 'N')
	pos(1, 2)
	renderPress(m, tea.KeyEnter)
	if !m.grid.Detail() || !strings.Contains(ansi.Strip(m.View().Content), "Tokyo") {
		t.Fatal("missing record")
	}
	renderPress(m, tea.KeyEsc)
	if m.grid.Detail() || m.query == "" {
		t.Fatal("leaving a record cleared the search")
	}
	renderPress(m, '/')
	if _, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"}); cmd != nil || !m.input.Focused() || m.input.Value() != "q" {
		t.Fatal("a search key quit the viewer")
	}
	renderPress(m, tea.KeyEsc)
	if m.query != "belém" || m.input.Focused() {
		t.Fatal("cancel lost the previous search")
	}
	renderPress(m, tea.KeyEsc)
	if m.query != "" || len(m.matches) > 0 || renderPress(m, 'q') == nil {
		t.Fatal("clear search then quit")
	}
}

func TestRenderViewGeometry(t *testing.T) {
	t.Setenv("LAZYDB_MOUSE", "1")
	data := &db.QueryResult{
		Columns:   []string{"name\n\x1b", "a", "b", "c"},
		Rows:      [][]string{{"東京 ☕", "", "", "NULL"}, {"São Paulo\x1b[31m", "2", "3", "4"}},
		Nulls:     [][]bool{{false, true, false, false}, {false, false, false, false}},
		Truncated: true,
	}
	m := newRenderView(data, "jsonl")
	check := func(w, h int) string {
		t.Helper()
		m.Update(tea.WindowSizeMsg{Width: w, Height: h})
		v := m.View()
		s := ansi.Strip(v.Content)
		lines := strings.Split(s, "\n")
		if !v.AltScreen || len(lines) > h || strings.Contains(v.Content, "\x1b[31m") {
			t.Fatalf("invalid frame %dx%d: %q", w, h, v.Content)
		}
		for _, l := range lines {
			if ansi.StringWidth(l) > w {
				t.Fatalf("overflow at %dx%d: %q", w, h, l)
			}
		}
		if w >= 24 && h >= 5 && (!strings.Contains(lines[0], "truncated") || len(lines) != h) {
			t.Fatalf("lost truncation or height: %q", s)
		}
		return s
	}
	check(12, 2)
	check(24, 5)
	check(32, 12)
	s := check(90, 14)
	for _, value := range []string{"東京", "NULL", "''", "'NULL'", "␛[31m", "name↵␛"} {
		if !strings.Contains(s, value) {
			t.Fatalf("missing %q: %s", value, s)
		}
	}
	m.Update(tea.MouseClickMsg{X: 3, Y: 3, Button: tea.MouseLeft})
	if r, c := m.grid.Cursor(); r != 1 || c != 0 {
		t.Fatal("click", r, c)
	}
	m.Update(tea.MouseWheelMsg{Y: 2, Button: tea.MouseWheelUp})
	if r, _ := m.grid.Cursor(); r != 0 {
		t.Fatal("wheel", r)
	}
	renderPress(m, '/')
	m.Update(tea.PasteMsg{Content: strings.Repeat("東京", 45)})
	check(24, 5)
	renderPress(m, tea.KeyEnter)
	if !strings.Contains(check(44, 10), "No matches") {
		t.Fatal("missing empty search status")
	}
	renderPress(m, tea.KeyEnter)
	check(24, 5)
	check(66, 8)
	renderPress(m, tea.KeyEsc)
	check(90, 14)
}

func TestRenderViewEmpty(t *testing.T) {
	t.Setenv("LAZYDB_MOUSE", "0")
	m := newRenderView(&db.QueryResult{Columns: []string{"a", "b"}}, "csv")
	m.Update(tea.WindowSizeMsg{Width: 48, Height: 8})
	for _, key := range []rune{tea.KeyEnter, 'l', 'P', 'n', 'G', 'y'} {
		if renderPress(m, key) != nil {
			t.Fatalf("unexpected command for %q", key)
		}
	}
	if v := m.View(); v.MouseMode != tea.MouseModeNone || !strings.Contains(ansi.Strip(v.Content), "No rows") {
		t.Fatal(v.Content)
	}
}
