package cli

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/analysis"
	"github.com/lealencar/lazydb/internal/db"
)

func TestOpenAnalysisViewer(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", "")
	t.Setenv("LAZYDB_MOUSE", "1")
	t.Setenv("LAZYDB_REDUCE_MOTION", "1")
	meta, rows, err := analysis.Read(t.Context(), saveAnalysisFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	m := newAnalysisView(meta, rows)
	send := func(msg tea.Msg) tea.Cmd {
		t.Helper()
		model, cmd := m.Update(msg)
		if model != m {
			t.Fatal("lost analysis metadata")
		}
		return cmd
	}
	press := func(code rune) tea.Cmd { return send(tea.KeyPressMsg{Code: code}) }
	check := func(w, h int, want ...string) {
		t.Helper()
		send(tea.WindowSizeMsg{Width: w, Height: h})
		frame := m.View()
		text := ansi.Strip(frame.Content)
		lines := strings.Split(text, "\n")
		if !frame.AltScreen || len(lines) > h || strings.Contains(text, "secret") || strings.Contains(text, "private") {
			t.Fatal(text)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > w {
				t.Fatalf("overflow at %dx%d: %q", w, h, line)
			}
		}
		if w >= 24 && h >= 5 && (len(lines) != h || !strings.Contains(lines[0], "PARTIAL") || !strings.Contains(lines[0], "/2")) {
			t.Fatalf("lost partial result or count at %dx%d: %q", w, h, text)
		}
		for _, s := range want {
			if !strings.Contains(text, s) {
				t.Fatalf("missing %q at %dx%d: %q", s, w, h, text)
			}
		}
	}
	check(100, 12, "masked [0 1]", "row 1/2", "Belém", "[REDACTED]", "NULL", "''",
		"Captured "+meta.CapturedAt.Format(time.RFC3339), "Expires "+meta.ExpiresAt.Format(time.RFC3339))
	send(tea.MouseClickMsg{X: 3, Y: 3, Button: tea.MouseLeft})
	if r, c := m.grid.Cursor(); r != 1 || c != 0 {
		t.Fatal(r, c)
	}
	press('g')
	press('P')
	press('/')
	// Search for a fragment. The status line echoes the typed query,
	// while the complete original cell must never appear in a frame.
	send(tea.PasteMsg{Content: "secr"})
	press(tea.KeyEnter)
	check(64, 9, "No matches")
	press('/')
	send(tea.PasteMsg{Content: "belém"})
	check(24, 5)
	press(tea.KeyEnter)
	if r, c := m.grid.Cursor(); r != 0 || c != 2 || m.pinned != 0 {
		t.Fatal(r, c, m.pinned)
	}
	press(tea.KeyEnter)
	press('/')
	send(tea.PasteMsg{Content: "email"})
	check(24, 8, "Captured", "Expires")
	press(tea.KeyEnter)
	press('n')
	if r, c := m.grid.Cursor(); !m.grid.Detail() || r != 0 || c != 1 {
		t.Fatal("duplicate field lookup", r, c)
	}
	press(tea.KeyRight)
	check(12, 2, "Resize")
	check(24, 5, "[REDACTED]")
	check(31, 9, "Captured", "Expires")
	check(90, 14, "Record", "masked [0 1]")
	if value, ok := m.grid.Selected(); !ok || value != "[REDACTED]" {
		t.Fatal("unsafe copy source")
	}
	press(tea.KeyEsc)
	if m.grid.Detail() || m.query != "belém" || m.pinned != 0 || press('q') == nil {
		t.Fatal("lost search, pin or quit")
	}
}

func TestOpenAnalysisEmptyAndWide(t *testing.T) {
	t.Setenv("LAZYDB_MOUSE", "0")
	data := &db.QueryResult{Columns: []string{"city"}}
	m := newAnalysisView(analysis.Metadata{ColumnCount: 1}, data)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	v := m.View()
	for _, want := range []string{"Complete", "no masks", "0/0", "No rows"} {
		if !strings.Contains(ansi.Strip(v.Content), want) || v.MouseMode != tea.MouseModeNone {
			t.Fatal(v.Content)
		}
	}
	data = &db.QueryResult{Truncated: true}
	meta := analysis.Metadata{Truncated: true, ColumnCount: 256}
	for i := range meta.ColumnCount {
		data.Columns = append(data.Columns, fmt.Sprintf("東京%d", i))
		meta.MaskedColumns = append(meta.MaskedColumns, i)
	}
	m = newAnalysisView(meta, data)
	m.Update(tea.WindowSizeMsg{Width: 68, Height: 10})
	if out := ansi.Strip(m.View().Content); !strings.Contains(out, "256 masked") || !strings.Contains(out, "PARTIAL") {
		t.Fatal(out)
	}
}
