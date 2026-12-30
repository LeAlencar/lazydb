package cellview

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/db"
)

func textCell(raw string) *Model {
	return New(&db.QueryResult{Columns: []string{"note"}, Rows: [][]string{{raw}}}, 0, 0, 0)
}

func TestCellViewFormats(t *testing.T) {
	const raw = `{"value":1.200e+4,"value":"東京","items":[true,null]}`
	m := textCell(raw)
	if m.mode != "JSON" || strings.Count(m.pretty, `"value"`) != 2 || !strings.Contains(m.pretty, "1.200e+4,\n") || !strings.Contains(m.pretty, "東京") {
		t.Fatal(m.pretty)
	}
	m.Input(tea.KeyPressMsg{Code: 't'}, 32, 12)
	if m.content() != m.text || m.source.Rows[0][0] != raw || !strings.Contains(m.text, `\"value\"`) {
		t.Fatal("text view changed JSON")
	}
	m.Input(tea.KeyPressMsg{Code: 't'}, 32, 12)
	if m.mode != "JSON" {
		t.Fatal("toggle did not restore formatting")
	}
	const doc = `<?xml version="1.0"?><r xmlns:p="urn:example"><p:x a="1"/><y>東京 &amp; Café</y></r>`
	xml := textCell(doc)
	if xml.mode != "XML" || !strings.Contains(xml.pretty, "\n  <p:x a=\"1\"/>\n  <y>\n    東京 &amp; Café\n  </y>\n</r>") || xml.source.Rows[0][0] != doc {
		t.Fatal(xml.pretty)
	}
}

func TestCellViewInertFallback(t *testing.T) {
	for _, raw := range []string{
		`{"a":1}{"b":2}`, `[1,]`, "<x>", "<x><a></x>", "<x/><b/>", " <a/>tail",
		`<x a="1" a="2"/>`, `<!DOCTYPE x [<!ENTITY e SYSTEM "file:///synthetic">]><x>&e;</x>`,
		`<?xml-stylesheet href="https://example.invalid/x"?><root/>`, "<x>&unknown;</x>",
		strings.Repeat("[", maxDepth+1) + strings.Repeat("]", maxDepth+1),
		strings.Repeat("<x>", maxDepth+1) + strings.Repeat("</x>", maxDepth+1),
		"[" + strings.Repeat("1,", maxTokens) + "0]", "<x>" + strings.Repeat("<a/>", maxTokens) + "</x>",
		"[\xff]", "<x>\x1b[2J</x>",
	} {
		m := textCell(raw)
		if m.mode != "Text" || m.pretty != "" || m.warning == "" || m.source.Rows[0][0] != raw || strings.Contains(m.text, "\x1b") {
			t.Fatalf("unsafe fallback for %.32q", raw)
		}
	}
}

func TestCellViewEscapesAndLimits(t *testing.T) {
	for _, raw := range []string{"A\x1b]52;c;data\a\x00\r\n\t\u009b\u202e\xff", `{"x":"` + "\u009b\u202e" + `"}`, "<x>\u009b\u202e</x>"} {
		m := textCell(raw)
		m.field = escaped("name\x1b[2J")
		view := ansi.Strip(m.View(80, 12))
		if !utf8.ValidString(view) || strings.ContainsAny(view, "\x00\r\t\a\x1b\u009b\u202e") || !strings.Contains(view, `\u202e`) || !strings.Contains(view, `\x1b`) {
			t.Fatal(view)
		}
	}
	long := strings.Repeat("a", maxText-1) + "東" + strings.Repeat("private", 100000)
	m := textCell(long)
	if !m.cut || m.size != len(long) || !utf8.ValidString(m.text) || strings.Contains(m.text, "private") || strings.Contains(m.text, "\\x") || len(m.text) != maxText+1 {
		t.Fatal("preview cut a rune or used omitted bytes")
	}
	m.find("private")
	if len(m.matches) != 0 || !strings.Contains(ansi.Strip(m.View(24, 5)), "truncated") {
		t.Fatal("searched outside prefix or missing truncation")
	}
}

func TestCellViewSearchAndResize(t *testing.T) {
	m := textCell(strings.Repeat("x", 20) + "東京" + strings.Repeat("e\u0301", 400) + "東京")
	key := func(k rune) { m.Input(tea.KeyPressMsg{Code: k}, 24, 5) }
	key('/')
	m.Input(tea.PasteMsg{Content: "東京"}, 24, 5)
	key(tea.KeyEnter)
	if len(m.matches) != 2 || m.anchor != 21 {
		t.Fatal("search broke at a soft wrap", m.matches)
	}
	key('n')
	if m.match != 1 || m.anchor != m.matches[1] {
		t.Fatal("next match")
	}
	for _, size := range [][2]int{{32, 12}, {24, 5}, {80, 24}} {
		w, h := size[0], size[1]
		view := ansi.Strip(m.View(w, h))
		lines := strings.Split(view, "\n")
		if len(lines) != h || !strings.Contains(view, "2/2") || !strings.Contains(view, "> ") {
			t.Fatal(view)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) != w {
				t.Fatal("bad row width", line)
			}
		}
	}
	key('N')
	key('g')
	if m.match != 0 || m.anchor != 0 {
		t.Fatal("previous match or home")
	}
	key(tea.KeyPgDown)
	if m.anchor == 0 {
		t.Fatal("page down")
	}
	key(tea.KeyPgUp)
	if m.anchor != 0 {
		t.Fatal("page up")
	}
	key('/')
	m.Input(tea.PasteMsg{Content: strings.Repeat("界", 200000)}, 24, 5)
	if len(m.draft) > 128 || !utf8.ValidString(m.draft) {
		t.Fatal("unbounded paste")
	}
	key(tea.KeyEsc)
	if m.finding || m.term != "東京" {
		t.Fatal("cancel lost previous search")
	}
}
