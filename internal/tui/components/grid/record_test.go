package grid

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
)

func TestRecordSourceColumnAndLookup(t *testing.T) {
	g := New(&db.QueryResult{
		Columns: []string{"dup", "hidden", "dup", "id"},
		Rows: [][]string{
			{"first", "one", "second", "101"},
			{strings.Repeat("前", 180), "two", "東京\nraw", "102"},
		},
	})
	g.Arrange([]render.Column{{Index: 2}, {Index: 1, Hidden: true}, {Index: 3}, {Index: 0}})
	g.Pin(3)
	layout := g.Projection()
	g.SetCursor(0, 2)
	key := func(k string) { g.Key(k, 32, 4) }
	check := func(row, col int, value string) {
		t.Helper()
		if r, c := g.Cursor(); !g.Detail() || r != row || c != col {
			t.Fatalf("wanted record %d,%d, got %d,%d", row, col, r, c)
		}
		if v, ok := g.Selected(); !ok || v != value {
			t.Fatalf("selected %q, want %q", v, value)
		}
	}
	key("enter")
	key("left")
	check(0, 2, "second")
	key("l")
	key("right")
	check(1, 2, "東京\nraw")
	if v := ansi.Strip(g.View(24, 2)); !strings.Contains(v, "Row 2 · #3 dup") || !strings.Contains(v, "東京↵raw") {
		t.Fatal(v)
	}
	key("h")
	key("/")
	g.FieldInput(tea.PasteMsg{Content: "DuP👩‍💻"})
	key("backspace")
	key("enter")
	check(0, 0, "first")
	key("N")
	check(0, 2, "second")
	if v := ansi.Strip(g.View(32, 4)); !strings.Contains(v, "2/2") {
		t.Fatal(v)
	}
	key("/")
	key("q")
	key("esc")
	key("n")
	check(0, 0, "first")
	key("n")
	key("/")
	g.FieldInput(tea.PasteMsg{Content: "second"})
	key("enter")
	check(0, 2, "second")
	if !strings.Contains(ansi.Strip(g.View(32, 4)), "No match") {
		t.Fatal("searched values instead of fields")
	}
	key("/")
	g.FieldInput(tea.PasteMsg{Content: "HIDDEN"})
	key("enter")
	key("right")
	check(1, 1, "two")
	if v := ansi.Strip(g.View(48, 4)); !strings.Contains(v, "#2 hidden (hidden)") {
		t.Fatal(v)
	}
	key("enter")
	if r, c := g.Cursor(); g.Detail() || r != 1 || c != 2 || g.Projection() != layout || g.Pinned() != 3 {
		t.Fatal("hidden field changed the grid layout or lost its last visible cell")
	}
	key("enter")
	key("n")
	check(1, 2, "東京\nraw")
	key("enter")
	key("left")
	if r, c := g.Cursor(); r != 1 || c != 3 {
		t.Fatal("grid did not resume pinned order")
	}
}

func TestRecordWrappedLinesResizeAndBoundaries(t *testing.T) {
	const cluster = "東e\u0301👩‍💻"
	g := New(&db.QueryResult{
		Columns: []string{"long\nheader\x1b[2J" + strings.Repeat("界", 20), "note", "tail"},
		Rows:    [][]string{{"A", strings.Repeat(cluster, 40) + "END", "Z"}, {strings.Repeat("前", 90), "B", "C"}},
	})
	g.SetCursor(0, 1)
	g.Key("enter", 60, 8)
	view := func(w, h int) string {
		t.Helper()
		s := g.View(w, h)
		if s != g.UnfocusedView(w, h) || strings.Contains(s, "\x1b[2J") || strings.Count(s, "\n")+1 > h {
			t.Fatalf("bad frame %dx%d: %q", w, h, s)
		}
		for _, line := range strings.Split(s, "\n") {
			if ansi.StringWidth(line) > w {
				t.Fatalf("overflow %d: %q", w, line)
			}
		}
		return ansi.Strip(s)
	}
	for width := 1; width <= 80; width++ {
		view(width, 1+width%8)
	}
	var wrapped strings.Builder
	var lastLine string
	for i := 0; i < 100; i++ {
		s := view(24, 2)
		if !strings.Contains(s, "#2 note") {
			break
		}
		_, value, ok := strings.Cut(s, "│ ")
		if !ok {
			t.Fatal(s)
		}
		wrapped.WriteString(value)
		lastLine = s
		g.Key("down", 24, 2)
	}
	if wrapped.String() != g.Data.Rows[0][1] {
		t.Fatalf("wrapped value changed: %q", wrapped.String())
	}
	g.Key("up", 24, 2)
	if s := view(24, 2); s != lastLine {
		t.Fatal(s)
	}
	if s := view(78, 4); !strings.Contains(s, "#2 note") || !strings.Contains(s, "D\n") {
		t.Fatal(s)
	}
	g.Key("pgup", 78, 4)
	before := view(78, 4)
	g.Key("left", 78, 4)
	if view(78, 4) != before {
		t.Fatal("first row boundary reset wrapped line")
	}
	g.Key("right", 78, 4)
	if s := view(24, 2); !strings.Contains(s, "Row 2 · #2 note") || !strings.Contains(s, "│ B") {
		t.Fatal(s)
	}
	g.Key("home", 24, 2)
	before = view(24, 2)
	g.Key("pgup", 24, 2)
	if view(24, 2) != before || !strings.Contains(before, "long↵header␛[2J") {
		t.Fatal(before)
	}
	g.Key("end", 24, 2)
	before = view(24, 2)
	for _, k := range []string{"right", "down", "pgdown", "G"} {
		g.Key(k, 24, 2)
		if view(24, 2) != before || !strings.Contains(before, "│ C") {
			t.Fatalf("last line changed on %s: %s", k, before)
		}
	}
	g.Key("enter", 24, 2)
	if r, c := g.Cursor(); r != 1 || c != 2 {
		t.Fatal("return lost last selected cell", r, c)
	}
}

func TestRecordResizeKeepsReadingPosition(t *testing.T) {
	value := strings.Repeat("界", 16) + "TARGET" + strings.Repeat("界", 100)
	g := New(&db.QueryResult{Columns: []string{"note"}, Rows: [][]string{{value}}})
	g.Key("enter", 25, 2)
	g.Key("down", 25, 2)
	g.Key("down", 25, 2)
	for _, w := range []int{25, 50, 25} {
		if s := ansi.Strip(g.View(w, 2)); !strings.Contains(s, "TARGET") {
			t.Fatalf("lost reading position after resize to %d: %q", w, s)
		}
	}
}

func TestRecordNullLiteralAndEmpty(t *testing.T) {
	g := New(&db.QueryResult{
		Columns: []string{""},
		Rows:    [][]string{{""}, {"NULL"}, {""}},
		Nulls:   [][]bool{{true}, {false}, {false}},
	})
	g.Key("enter", 24, 2)
	for _, want := range []string{"NULL", "'NULL'", "''"} {
		view := ansi.Strip(g.View(24, 2))
		if !strings.Contains(view, "#1 (unnamed)") || !strings.HasSuffix(view, "│ "+want) {
			t.Fatal(view)
		}
		g.Key("right", 24, 2)
	}
}
