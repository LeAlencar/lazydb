package render

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/theme"
)

func sparkGrid(values ...string) Grid {
	d := &db.QueryResult{Columns: []string{"day", "cost"}, Numeric: []bool{true, true}}
	for i, value := range values {
		d.Rows = append(d.Rows, []string{strconv.Itoa(i + 1), value})
		d.Nulls = append(d.Nulls, []bool{false, value == "NULL"})
	}
	g := NewGrid(d)
	g.Sparkline = &Sparkline{Value: 1, Order: 0}
	return g
}

func TestSparklineScaleAndGaps(t *testing.T) {
	old := theme.Icons
	t.Cleanup(func() { theme.Icons = old })
	theme.Icons = true
	for _, tc := range []struct {
		values []string
		want   string
	}{
		{[]string{"-3", "0", "3"}, "▁[▅]█  min -3  max 3"},
		{[]string{"-1", "-2", "-3"}, "█[▅]▁  min -3  max -1"},
		{[]string{"0", "0", "0"}, "▄[▄]▄  min 0  max 0"},
		{[]string{"-5.20", "-5.2"}, "▄[▄]  min -5.20  max -5.20"},
		{[]string{"1", "NULL", "NaN", "+Inf", "1e999999", "0xF", "1_0", strings.Repeat("1", 65), "2"}, "▁[-]------█  min 1  max 2"},
		{[]string{"-1e308", "1e308"}, "▁[█]  min -1e308  max 1e308"},
		{[]string{"9007199254740992", "9007199254740993"}, "▁[█]  min 9007199254740992  max 9007199254740993"},
		{[]string{"NULL", "NaN", "1"}, "Need two numeric values"},
	} {
		g := sparkGrid(tc.values...)
		view := ansi.Strip(g.Window(128, 16, 1, 1))
		if !strings.HasSuffix(view, tc.want) {
			t.Errorf("want %q at end of\n%s", tc.want, view)
		}
	}
	theme.Icons = false
	g := sparkGrid("1", "NULL", "3")
	if view := ansi.Strip(g.Window(80, 6, 1, 1)); !strings.HasSuffix(view, "1[-]8  min 1  max 3") {
		t.Fatal(view)
	}
}

func TestSparklineOrder(t *testing.T) {
	for _, tc := range []struct {
		keys    []string
		numeric bool
		want    string
	}{
		{[]string{"9007199254740992", "9007199254740993", "9007199254740994"}, true, "asc"},
		{[]string{"3", "2", "-1"}, true, "desc"},
		{[]string{"1", "1.0", "2"}, true, ""},
		{[]string{"1", "3", "2"}, true, ""},
		{[]string{"1", "NULL", "3"}, true, ""},
		{[]string{"2025-12-31", "2026-01-01", "2026-02-01"}, false, "asc"},
		{[]string{"2026-01-01 09:00:00", "2026-01-01 08:00:00", "2026-01-01 07:00:00"}, false, "desc"},
		{[]string{"2026-01-01T01:00:00-03:00", "2026-01-01T03:00:00Z", "2026-01-01T02:00:00Z"}, false, "desc"},
		{[]string{"2026-01-01 01:00:00-03", "2026-01-01 03:00:00+00", "2026-01-01 02:00:00+00"}, false, "desc"},
		{[]string{"apples", "oranges", "pears"}, false, ""},
	} {
		g := sparkGrid("1", "2", "3")
		g.Data.Numeric[0] = tc.numeric
		for i, key := range tc.keys {
			g.Data.Rows[i][0], g.Data.Nulls[i][0] = key, key == "NULL"
		}
		got := ansi.Strip(g.Window(90, 6, 0, 1))
		if tc.want == "" {
			if !strings.Contains(got, "Need unique ordered") || strings.Contains(got, "min 1") {
				t.Errorf("compared unordered values\n%s", got)
			}
		} else if !strings.Contains(got, "cost by day "+tc.want+"  rows 1-3") {
			t.Error(got)
		}
	}
}

func TestSparklineProjectionAndLayout(t *testing.T) {
	g := sparkGrid("1", "2", "3", "4", "5", "6", "7", "8", "9")
	g.Data.Columns[1] = "金額\x1b[2J\n"
	g.Arrange([]Column{{Index: 1}, {Index: 0}})
	g.Pin(0)
	for w := 1; w <= 90; w++ {
		for h := 1; h <= 8; h++ {
			view := g.Window(w, h, 5, 1)
			lines := strings.Split(view, "\n")
			if len(lines) > h || strings.Contains(view, "\x1b[2J") {
				t.Fatalf("%dx%d unsafe frame %q", w, h, view)
			}
			for _, line := range lines {
				if ansi.StringWidth(line) > w {
					t.Fatalf("%dx%d overflow %q", w, h, ansi.Strip(line))
				}
			}
		}
	}
	// A six-line pane holds one header, three data rows and the two chart lines.
	screen := ansi.Strip(g.Window(80, 6, 5, 1))
	if !strings.Contains(screen, "by day asc  rows 5-7") || !strings.HasSuffix(screen, "min 5  max 7") {
		t.Fatal(screen)
	}
	if r, c, ok := g.CellAt(2, 1, 80, 6, 5, 1); !ok || r != 4 || c != 0 {
		t.Fatalf("click targeted %d/%d", r, c)
	}
	if _, _, ok := g.CellAt(2, 4, 80, 6, 5, 1); ok {
		t.Fatal("chart accepted a cell click")
	}
	for _, hidden := range []int{0, 1} {
		g.Arrange([]Column{{Index: 0, Hidden: hidden == 0}, {Index: 1, Hidden: hidden == 1}})
		screen := ansi.Strip(g.PassiveWindow(80, 6, 5, 1-hidden))
		if !strings.Contains(screen, "Keep both columns") || strings.Contains(screen, "min 5") || strings.Contains(screen, Cell(g.Data.Columns[hidden])) {
			t.Fatal(screen)
		}
	}
}

func TestSparklineBoundedSample(t *testing.T) {
	g := sparkGrid("1", "2")
	// Rows outside the 48-point sample have no cells. Accessing even one
	// would panic, including when the terminal has room for more rows.
	g.Data.Rows = make([][]string, 100000)
	const row = 50000
	for i := row - 24; i < row+24; i++ {
		g.Data.Rows[i] = []string{strconv.Itoa(i), strconv.Itoa(i)}
	}
	v := g.viewport(150, 500, row, 1)
	chart := ansi.Strip(strings.Join(g.sparklineLines(v, 150, row), "\n"))
	if !strings.Contains(chart, "rows 49977-50024") || !strings.HasSuffix(chart, "min 49976  max 50023") {
		t.Fatal(chart)
	}
}

func BenchmarkSparkline(b *testing.B) {
	for _, rows := range []int{100, 100000} {
		b.Run(fmt.Sprint(rows), func(b *testing.B) {
			g := sparkGrid("0")
			g.Data.Rows = make([][]string, rows)
			for i := range g.Data.Rows {
				g.Data.Rows[i] = []string{strconv.Itoa(i), "15.75"}
			}
			v := g.viewport(120, 24, rows/2, 1)
			b.ReportAllocs()
			for b.Loop() {
				g.sparklineLines(v, 120, rows/2)
			}
		})
	}
}
