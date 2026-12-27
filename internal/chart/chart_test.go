package chart

import (
	"bufio"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
)

func html(t *testing.T, p *Plot) string {
	t.Helper()
	var b strings.Builder
	w := bufio.NewWriter(&b)
	p.HTML(w)
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestSignedSparseSeries(t *testing.T) {
	data := &db.QueryResult{Columns: []string{"場所", "cost"}, Rows: [][]string{{"南", "-10.20"}, {"a\x1b[31m", ""}, {"<north>", "0"}, {"西", "10.20"}}, Nulls: [][]bool{nil, {false, true}}}
	for _, kind := range []string{"line", "bar"} {
		p, err := New(Spec{Kind: kind, X: "場所", Y: "cost", Unit: "€ & $"}, data)
		if err != nil || p.fraction(-10.2) != 0 || p.fraction(0) != .5 || p.fraction(10.2) != 1 {
			t.Fatalf("bad range: %#v %v", p, err)
		}
		for width := 1; width <= 100; width++ {
			text := p.Terminal(width)
			for line := range strings.SplitSeq(text, "\n") {
				if ansi.StringWidth(line) > width || strings.ContainsRune(line, '\x1b') {
					t.Fatalf("%s width %d: %q", kind, width, line)
				}
			}
			if width >= 40 && (!strings.Contains(text, "-10.20") || !strings.Contains(text, "missing") || !strings.Contains(text, "€ & $") || !strings.Contains(text, "南")) {
				t.Fatal(text)
			}
		}
		page := html(t, p)
		for _, want := range []string{"€ &amp; $", "× missing (1)", "&lt;north&gt;", "南"} {
			if !strings.Contains(page, want) {
				t.Fatal(page)
			}
		}
		if kind == "line" && (strings.Count(page, "<circle") != 3 || strings.Count(page, `stroke-width="2"`) != 1) {
			t.Fatal("line connected across missing point", page)
		}
		if kind == "bar" && (strings.Count(page, "<rect") != 3 || !strings.Contains(p.bar(p.points[0], 9), "████│    ") || !strings.Contains(p.bar(p.points[3], 9), "    │████")) {
			t.Fatal(page)
		}
	}
}

func TestConservativeAuto(t *testing.T) {
	for _, tc := range []struct{ first, second, kind string }{
		{"Belém", "Osaka", "bar"}, {"2020-01-01", "2020-01-02", "line"},
		{"2020-01-01", "Osaka", ""}, {"Osaka", "2020-01-01", ""}, {"2020-01-02", "2020-01-01", ""},
		{"a", "a", ""}, {"123", "456", ""}, {"", "a", ""}, {"true", "false", ""},
	} {
		data := &db.QueryResult{Columns: []string{"qty", "label"}, Numeric: []bool{true, false}, Rows: [][]string{{"1", tc.first}, {"2", tc.second}}}
		p, err := New(Spec{Kind: "auto"}, data)
		if err != nil || (p == nil) != (tc.kind == "") || p != nil && p.spec.Kind != tc.kind {
			t.Fatal(tc, p, err)
		}
	}
}

func TestEmptyAndExtremeValues(t *testing.T) {
	s := Spec{Kind: "line", X: "x", Y: "y"}
	r := &db.QueryResult{Columns: []string{"x", "y"}}
	p, err := New(s, r)
	if err != nil || !strings.Contains(p.Terminal(40), "No rows") || strings.Contains(html(t, p), "<svg") {
		t.Fatal(err)
	}
	for _, v := range []string{"NaN", "Infinity", "0xff", "1_0", "1e400", "-2e-400", "", "[REDACTED]", strings.Repeat("1", 257)} {
		r.Rows = [][]string{{"a", v}}
		if _, err := New(s, r); err == nil {
			t.Fatal("accepted", v)
		}
	}
	for _, v := range []string{"0", "1.7976931348623157e+308", "5e-324"} {
		r.Rows = [][]string{{"a", "-" + v}, {"b", v}}
		p, err := New(s, r)
		if err != nil || strings.Contains(html(t, p), "NaN") || !strings.Contains(p.Terminal(32), "●") {
			t.Fatal(err)
		}
	}
	r.Rows = make([][]string, MaxRows+1)
	if _, err := New(s, r); err == nil {
		t.Fatal("accepted unbounded series")
	}
}
