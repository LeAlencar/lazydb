package jsonview

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

func inspector(t *testing.T, raw string) *Model {
	t.Helper()
	m, err := New(raw)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func press(t *testing.T, m *Model, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if s, copy := m.Key(k); copy || s != "" {
			t.Fatalf("unexpected copy for %q: %q", k, s)
		}
	}
}

func selected(t *testing.T, m *Model, path, raw string) {
	t.Helper()
	if got, ok := m.Key("p"); !ok || got != path {
		t.Fatalf("copied path %q, want %q", got, path)
	}
	if got, ok := m.Key("y"); !ok || got != raw {
		t.Fatalf("copied value %q, want %q", got, raw)
	}
}

func TestPreservesSourceOrderAndTokens(t *testing.T) {
	const raw = `{
		"z" : 900719925474099312345,
		"a" : [ -0.0200e+1000, "a\n\u00e9", null ],
		"z" : true,
		""  : {}
	}`
	m := inspector(t, " \t"+raw+"\n")
	selected(t, m, "$", raw)
	press(t, m, "right")
	selected(t, m, "$.z", "900719925474099312345")
	press(t, m, "j")
	selected(t, m, "$.a", `[ -0.0200e+1000, "a\n\u00e9", null ]`)
	press(t, m, "down")
	selected(t, m, "$.z", "true")
	press(t, m, "j", "j", "enter")
	selected(t, m, `$[""]`, "{}")
	press(t, m, "up", "k", "right", "l")
	selected(t, m, "$.a[0]", "-0.0200e+1000")
	press(t, m, "j")
	selected(t, m, "$.a[1]", `"a\n\u00e9"`)
	press(t, m, "j")
	selected(t, m, "$.a[2]", "null")
}

func TestNestedFoldsAndQuotedPaths(t *testing.T) {
	const raw = `{"top":[{"a.b":{"0":{"漢\"字":42}}}],"after":false}`
	m := inspector(t, raw)
	press(t, m, "l", "enter", "l", "space", "right", " ", "l", "right", "l")
	selected(t, m, `$.top[0]["a.b"]["0"]["漢\"字"]`, "42")
	press(t, m, "left")
	selected(t, m, `$.top[0]["a.b"]["0"]`, `{"漢\"字":42}`)
	press(t, m, "h", "j")
	selected(t, m, "$.after", "false")
	press(t, m, "left")
	selected(t, m, "$", raw)
	press(t, m, "h", "end", "down", "h")
	selected(t, m, "$", raw)
	press(t, m, "l", "G", "k")
	selected(t, m, `$.top[0]["a.b"]["0"]`, `{"漢\"字":42}`)
	press(t, m, "g", "up", "unbound")
	selected(t, m, "$", raw)
}

func TestScalarsAndEmptyContainers(t *testing.T) {
	for _, raw := range []string{"null", `"null"`, `"NULL"`, `""`, "-1.5", "false", "{}", "[]"} {
		m := inspector(t, raw)
		press(t, m, "enter", "space", "left", "right", "down", "up", "pgdown", "pgup")
		selected(t, m, "$", raw)
		screen := ansi.Strip(m.View(80, 12))
		if !strings.Contains(screen, "$: "+raw) || strings.Contains(screen, "enter ") {
			t.Fatalf("unexpected scalar view for %s\n%s", raw, screen)
		}
	}
}

func TestRejectInvalidAndExcessiveInput(t *testing.T) {
	for _, raw := range []string{"", " \t", "NULL", "01", "1 true", "[]{}", "null\u00a0", "[", "[1,]", "[1}", `{"a":}`, `{"a":1,}`, `{"a" 1}`, "\"\xff\"", "\"\x1b[31m\"", "secret"} {
		if m, err := New(raw); err == nil || m != nil || err != invalidJSON {
			t.Errorf("invalid input %q returned %v, %v", raw, m, err)
		}
	}
	nested := func(depth int) string {
		return strings.Repeat("[", depth) + "0" + strings.Repeat("]", depth)
	}
	array := "[" + strings.Repeat("0,", maxNodes-2) + "0"
	large := `"` + strings.Repeat("x", maxBytes-2) + `"`
	for _, tc := range []struct{ good, bad, reason string }{
		{nested(maxDepth), nested(maxDepth + 1), "nested"},
		{array + "]", array + ",0]", "values"},
		{large, large + " ", "MiB"},
	} {
		inspector(t, tc.good)
		if m, err := New(tc.bad); m != nil || err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Errorf("expected limit error for %s, got %v", tc.reason, err)
		}
	}
}

func TestViewportAndContext(t *testing.T) {
	m := inspector(t, `[{"hidden":1},1,2,3,4,5,6,7,8,9,10,11,12,13,14,15]`)
	if s := ansi.Strip(m.View(32, 11)); !strings.Contains(s, "enter collapse") || !strings.Contains(s, "esc") {
		t.Fatal(s)
	}
	screen := ansi.Strip(m.View(84, 10))
	if strings.Contains(screen, "hidden") || !strings.Contains(screen, "enter collapse") {
		t.Fatal(screen)
	}
	press(t, m, "j")
	if s := ansi.Strip(m.View(84, 10)); !strings.Contains(s, "enter expand") || !strings.Contains(s, "$[0]") {
		t.Fatal(s)
	}
	press(t, m, "home", "pgdown")
	selected(t, m, "$[4]", "4")
	press(t, m, "pgup", "end")
	selected(t, m, "$[15]", "15")
	screen = ansi.Strip(m.View(84, 8))
	for _, want := range []string{"JSON inspector", "17/17", "$[15]", "[15]: 15", "h parent", "y value", "p path", "esc close"} {
		if !strings.Contains(screen, want) {
			t.Errorf("missing %q in\n%s", want, screen)
		}
	}
	press(t, m, "pgup")
	selected(t, m, "$[12]", "12")
}

func TestLongTokensStayBoundedOnScreen(t *testing.T) {
	key := strings.Repeat("漢", 10_000) + "last"
	value := `"` + strings.Repeat("\u0301", 100_000) + `"`
	m := inspector(t, `{"`+key+`":`+value+`}`)
	press(t, m, "j")
	screen := ansi.Strip(m.View(42, 12))
	if !utf8.ValidString(screen) || !strings.Contains(screen, `last"]`) || len(screen) > 4096 {
		t.Fatalf("unexpected long-token view (%d bytes): %.300q", len(screen), screen)
	}
	selected(t, m, `$["`+key+`"]`, value)
}

func TestTerminalSafetyAndDimensions(t *testing.T) {
	const value = `"👩‍💻é漢字\u001b[2J\n\t` + "\u009b\u007f\u2028\u2029\u2066" + `"`
	m := inspector(t, `{"\u001b]52;test`+"\u202e"+`":{"深い名前のキー":[`+value+`]}}`)
	press(t, m, "j", "enter", "j", "enter", "j")
	if s, ok := m.Key("y"); !ok || s != value {
		t.Fatalf("copied %q, want raw value %q", s, value)
	}
	for _, h := range []int{-1, 0, 1, 2, 3, 4, 5, 6, 10, 24} {
		for _, w := range []int{-1, 0, 1, 2, 4, 6, 9, 10, 17, 18, 24, 32, 39, 45, 68, 121} {
			view := m.View(w, h)
			if w <= 0 || h <= 0 {
				if view != "" {
					t.Fatalf("non-empty %dx%d view", w, h)
				}
				continue
			}
			lines := strings.Split(view, "\n")
			if len(lines) != h || !utf8.ValidString(view) {
				t.Fatalf("invalid %dx%d view: %q", w, h, view)
			}
			for _, line := range lines {
				s := ansi.Strip(line)
				if ansi.StringWidth(line) != w || ansi.StringWidth(s) != w {
					t.Fatalf("%dx%d line width %d: %q", w, h, ansi.StringWidth(line), s)
				}
				for _, r := range s {
					if unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control, unicode.Zl, unicode.Zp) {
						t.Fatalf("control character %U in %q", r, s)
					}
				}
			}
		}
	}
}

func FuzzValue(f *testing.F) {
	for _, raw := range []string{`{"a":"b","q":[-1.0,null]}`, `["",{}]`, " 2e5000 ", "null", `{"x":1,}`} {
		f.Add(raw)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > 512 {
			t.Skip()
		}
		m, err := New(raw)
		if err != nil {
			return
		}
		if !utf8.ValidString(raw) || !json.Valid([]byte(raw)) {
			t.Fatalf("accepted invalid JSON %q", raw)
		}
		selected(t, m, "$", strings.Trim(raw, " \t\r\n"))
		press(t, m, "down", "right", "end", "h", "enter")
		if s, ok := m.Key("y"); !ok || !json.Valid([]byte(s)) {
			t.Fatalf("copied invalid JSON %q", s)
		}
	})
}
