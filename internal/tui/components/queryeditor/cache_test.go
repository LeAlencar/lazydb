package queryeditor

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
)

func TestListingCache(t *testing.T) {
	original := theme.Active.Name
	defer theme.Set(original)
	m := setupModel()
	m.SetQuery("SELECT '東京', 12\nFROM cities")
	check := func() {
		t.Helper()
		got, start := m.sqlWindow()
		expected, _ := render.EditorSQL(m.textarea.Value(), m.width-1, m.cursorLine(), m.textarea.Column())
		if !slices.Equal(got, expected[start:min(start+m.editorHeight(), len(expected))]) {
			t.Fatal("stale SQL layout")
		}
	}
	check()
	first := &m.listing.lines[0]
	check()
	if first != &m.listing.lines[0] {
		t.Fatal("unchanged SQL was re-rendered")
	}
	m.SetSize(18, 12)
	check()
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	check()
	m, _ = m.Update(keyPress('x'))
	check()
	m.SetFocused(false)
	check()
	theme.Toggle()
	check()
	other := setupModel()
	other.SetQuery("SELECT 2")
	other.View()
	if other.listing == m.listing {
		t.Fatal("workspaces share an SQL cache")
	}
	m.SetQuery("")
	if a, b := m.View(), m.View(); a != b {
		t.Fatal("placeholder accumulated across frames")
	}
}
