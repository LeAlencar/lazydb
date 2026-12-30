package cli

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
)

func TestCellViewOfflineMasks(t *testing.T) {
	raw := &db.QueryResult{Columns: []string{"name", "name"}, Rows: [][]string{{"private", "sensitive"}}, Truncated: true}
	mask, err := export.ParseMask([]string{"name"})
	if err != nil {
		t.Fatal(err)
	}
	data, err := mask.Apply(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, viewer := range []tea.Model{newRenderView(data, "json"), newDiffView(data, "changes"), &pagedView{renderView: newRenderView(data, "json"), total: -1}} {
		send := func(msg tea.Msg) {
			t.Helper()
			next, cmd := viewer.Update(msg)
			if cmd != nil {
				t.Fatalf("%T scheduled work for %v", viewer, msg)
			}
			viewer = next
		}
		key := func(code rune) { send(tea.KeyPressMsg{Code: code}) }
		send(tea.WindowSizeMsg{Width: 24, Height: 5})
		key('l')
		before := viewer.View().Content
		key('i')
		key('G')
		key('/')
		send(tea.PasteMsg{Content: "private"})
		key(tea.KeyEnter)
		v := ansi.Strip(viewer.View().Content)
		if !strings.Contains(v, "No matches") || !strings.Contains(v, "[REDACTED]") || !strings.Contains(v, "truncated") || strings.Contains(v, "sensitive") || strings.Count(v, "\n") != 4 {
			t.Fatalf("%T: %s", viewer, v)
		}
		key('q')
		if viewer.View().Content != before || raw.Rows[0][1] != "sensitive" {
			t.Fatalf("%T changed grid or raw data", viewer)
		}
	}
}
