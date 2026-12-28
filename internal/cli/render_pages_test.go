package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/rowdata"
)

func TestPagedView(t *testing.T) {
	t.Setenv("LAZYDB_MOUSE", "1")
	path := filepath.Join(t.TempDir(), "rows.json")
	const last = 2*rowdata.PageRows + 1
	var raw strings.Builder
	raw.WriteString(`{"columns":["secret","id","other","secret"],"rows":[`)
	for i := 0; i <= last; i++ {
		if i > 0 {
			raw.WriteByte(',')
		}
		label := "normal"
		if i == rowdata.PageRows || i == last {
			label = "Belém"
		}
		fmt.Fprintf(&raw, `["private","%s","hidden",null]`, label)
	}
	raw.WriteString(`],"truncated":true}`)
	if err := os.WriteFile(path, []byte(raw.String()), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := rowdata.OpenPager(t.Context(), path, "json", 0)
	if err != nil {
		t.Fatal(err)
	}
	mask, err := export.ParseMask([]string{"secret"})
	if err != nil {
		t.Fatal(err)
	}
	m := newPagedView(t.Context(), p, options{input: "json", mask: mask, stats: statsOptions{columns: []string{"id", "secret"}}})
	defer m.close()
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	finish := func(cmd tea.Cmd) {
		t.Helper()
		if cmd != nil {
			m.Update(cmd())
		}
		if m.err != nil {
			t.Fatal(m.err)
		}
	}
	send := func(msg tea.Msg) {
		t.Helper()
		_, cmd := m.Update(msg)
		if m.cancel != nil {
			finish(cmd)
		}
	}
	press := func(k rune) { t.Helper(); send(tea.KeyPressMsg{Code: k}) }
	find := func(needle string) { t.Helper(); press('/'); send(tea.PasteMsg{Content: needle}); press(tea.KeyEnter) }
	check := func(row, col int, want string) {
		t.Helper()
		v := ansi.Strip(m.View().Content)
		r, c := m.grid.Cursor()
		if r+m.grid.RowOffset != row || c != col || !strings.Contains(v, want) || strings.Contains(v, "private") || strings.Contains(v, "hidden") {
			t.Fatalf("wanted %d,%d %s, got %d,%d %s", row, col, want, r+m.grid.RowOffset, c, v)
		}
		for _, line := range strings.Split(v, "\n") {
			if ansi.StringWidth(line) > m.width {
				t.Fatalf("overflow %q", line)
			}
		}
	}
	finish(m.load(pageRequest{}))
	check(0, 0, "partial")
	if !slices.Equal(m.grid.Data.Columns, []string{"id", "secret", "secret"}) {
		t.Fatal(m.grid.Data.Columns)
	}
	press('P')
	find("belém")
	check(rowdata.PageRows, 0, "Belém")
	press('n')
	check(last, 0, "truncated")
	press('n')
	check(rowdata.PageRows, 0, "truncated")
	press('N')
	check(last, 0, "truncated")
	find("private")
	check(last, 0, "No matches")
	find("hidden")
	check(last, 0, "No matches")
	press(tea.KeyEsc)
	press('g')
	m.grid.SetCursor(rowdata.PageRows-1, 1)
	press(tea.KeyEnter)
	press(tea.KeyRight)
	check(rowdata.PageRows, 1, "Row 129")
	if value, _ := m.grid.Selected(); value != "[REDACTED]" || m.pinned != 0 {
		t.Fatal("lost mask or pin")
	}
	press('j')
	if value, _ := m.grid.Selected(); value != "NULL" {
		t.Fatal(value)
	}
	press(tea.KeyLeft)
	check(rowdata.PageRows-1, 2, "Row 128")
	press(tea.KeyEsc)
	send(tea.MouseWheelMsg{Button: tea.MouseWheelDown, Y: 1})
	check(rowdata.PageRows, 2, "truncated")
	press(tea.KeyPgUp)
	check(rowdata.PageRows-max(1, m.grid.PageRows(m.gridHeight())), 2, "truncated")
	press(tea.KeyPgDown)
	check(rowdata.PageRows, 2, "truncated")
	press('G')
	check(last, 2, "truncated")
	send(tea.WindowSizeMsg{Width: 24, Height: 5})
	check(last, 2, "truncated")
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'g'})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	finish(cmd)
	check(last, 2, "Cancelled")
	press('g')
	check(0, 2, "truncated")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, cmd := m.Update(checkFile{}); cmd == nil || m.err == nil || !strings.Contains(m.err.Error(), "reopen") {
		t.Fatal("stale page")
	}
}

func TestBrowseExportedParquet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.parquet")
	src := &db.QueryResult{Columns: []string{"x", "y"}, Rows: [][]string{{"90071992547409931234.00", ""}, {"", "NULL"}}, Nulls: [][]bool{{false, true}, nil}, Truncated: true}
	if _, err := export.Snapshot(t.Context(), src, export.Options{Parquet: path}); err != nil {
		t.Fatal(err)
	}
	p, err := rowdata.OpenPager(t.Context(), path, "parquet", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	page, err := p.Read(t.Context(), 0)
	if err != nil || !slices.Equal(page.Data.Rows[0], src.Rows[0]) || !slices.Equal(page.Data.Rows[1], src.Rows[1]) || !page.Data.IsNull(0, 1) || !page.Data.Truncated {
		t.Fatal(page, err)
	}
}
