package render

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/theme"
)

func TestPresetSQLAndSelectedRow(t *testing.T) {
	defer theme.Configure(config.Appearance{})
	const sql = "SELECT count(*), 'row', 42 -- note"
	grid := NewGrid(&db.QueryResult{Columns: []string{"id", "name"}, Rows: [][]string{{"1", "東京"}}})
	off := false
	for _, p := range theme.Presets {
		t.Run(p.Label, func(t *testing.T) {
			theme.Configure(config.Appearance{Theme: string(p.Name), Icons: &off})
			plain, _ := SQL(sql, 80, false, -1, 0)
			selected, _ := EditorSQLSelection(sql, 80, -1, 0, SQLSelection{EndCol: len(sql)})
			if plain[0] != "1 │ "+sql || ansi.Strip(selected[0]) != " 1  "+sql {
				t.Fatal("palette changed the SQL text")
			}
			style := lipgloss.NewStyle().Background(p.Selected)
			for token, want := range map[string]lipgloss.Style{
				"SELECT":  style.Foreground(p.Primary).Bold(true),
				"count":   style.Foreground(p.Secondary),
				"'row'":   style.Foreground(p.Success),
				"42":      style.Foreground(p.Warning),
				"-- note": style.Foreground(p.Muted).Italic(true),
			} {
				if !strings.Contains(selected[0], want.Render(token)) {
					t.Errorf("wrong style for %s in %q", token, selected[0])
				}
			}
			_, row, _ := strings.Cut(grid.Window(30, 3, 0, 0), "\n")
			base := ansi.NewStyle().ForegroundColor(p.Fg).BackgroundColor(p.Selected).String()
			if !strings.HasPrefix(row, base) || !strings.HasPrefix(ansi.Strip(row), "> ") || !strings.Contains(row, "東京") || ansi.StringWidth(row) != 30 {
				t.Fatalf("incorrect selected row with plain markers: %q", row)
			}
		})
	}
}
