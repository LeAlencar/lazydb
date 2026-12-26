package render

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
)

func TestSQLHighlighting(t *testing.T) {
	sql := "SELECT 'it''s FROM', \"WHERE\", count(*), $1, 12.30 -- select\n/* outer /* nested */ END */ FROM $tag$not a key$tag$"
	plain, _ := SQL(sql, 120, false, -1, 0)
	colored, _ := SQL(sql, 120, true, -1, 0)
	if got := strings.Join(plain, "\n"); got != "1 │ "+strings.ReplaceAll(sql, "\n", "\n2 │ ") {
		t.Fatal(got)
	}
	for i, s := range colored {
		if s == plain[i] || ansi.Strip(s) != plain[i] {
			t.Errorf("highlighted line %q", s)
		}
	}
	for _, token := range []string{"'it''s FROM'", "\"WHERE\"", "-- SELECT", "/* outer /* nested */ END */", "$tag$SELECT$tag$", "E'a\\'b'"} {
		got, _ := nextToken(token + "\nSELECT")
		if got != token {
			t.Errorf("got token %q, want %q", got, token)
		}
	}
}

func TestSQLCursorAndWrapping(t *testing.T) {
	src := "SELECT '東京世界', preço\nFROM clientes"
	lines, row := SQL(src, 16, true, 1, 5)
	if row < 1 || row >= len(lines) || !strings.Contains(ansi.Strip(lines[row]), "clientes") {
		t.Fatalf("caret %d: %q", row, lines)
	}
	for _, line := range lines {
		if !utf8.ValidString(line) || ansi.StringWidth(line) > 16 {
			t.Errorf("invalid line %q", line)
		}
	}
}

func TestGridWidthsAndTerminalText(t *testing.T) {
	g := NewGrid(&db.QueryResult{Columns: []string{"id", "name", "note"}, Numeric: []bool{true, false, false},
		Rows: [][]string{{"1", "João", "NULL"}, {"22", "東京", ""}, {"333", "Zoë", ""}, {"444", "🤝", "x\n\x1b[31m"}}, Nulls: [][]bool{nil, {false, false, true}}})
	table := g.Table(80, false)
	for _, want := range []string{"  1 │ João", "東京", "'NULL'", "│ NULL", "│ ''", "x↵␛[31m", "─┼─"} {
		if !strings.Contains(table, want) {
			t.Errorf("missing %q in\n%s", want, table)
		}
	}
	if strings.Contains(table, "\x1b") {
		t.Error("control sequence reached terminal")
	}
	lines := strings.Split(table, "\n")
	for _, line := range lines {
		if ansi.StringWidth(line) != ansi.StringWidth(lines[0]) {
			t.Errorf("misaligned %q", line)
		}
	}
	expanded := g.Table(15, false)
	if !strings.Contains(expanded, "Row 4") || !strings.Contains(expanded, "東京") {
		t.Fatal(expanded)
	}
	for _, line := range strings.Split(expanded, "\n") {
		if ansi.StringWidth(line) > 15 {
			t.Errorf("overflow: %q", line)
		}
	}
	if NewGrid(nil).Table(20, true) != "" {
		t.Fatal("nil result rendered data")
	}
}

func TestGridWindow(t *testing.T) {
	g := NewGrid(&db.QueryResult{Columns: []string{"first", "second", "last"}, Rows: [][]string{{"東京東京東京", "mid", "end"}, {"b", "c", "d"}}})
	line := ansi.Strip(g.Window(12, 3, 1, 2))
	if !strings.Contains(line, "last") || !strings.Contains(line, "d") || strings.Contains(line, "first") {
		t.Fatal(line)
	}
	if got := pad("東京東京", 5, false); got != "東京…" {
		t.Fatal(got)
	}
}
