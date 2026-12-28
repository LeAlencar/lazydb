package approval

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestSQLExportView(t *testing.T) {
	r := &Request{}
	r.Tool, r.Profile, r.Scope = "propose_export", "reader", "database-role"
	r.SQL, r.Directory = "SELECT 'é\\n' AS email\nFROM orders", "/out/\x1b[2J"
	r.Masks, r.Formats = []string{"email"}, []string{"csv"}
	r.Rows, r.FileBytes, r.CombinedBytes = 2, 65536, 65536
	for _, width := range []int{32, 100} {
		lines := listing(r, width, false)
		for _, line := range lines {
			if ansi.StringWidth(line) > width || strings.ContainsRune(line, '\x1b') {
				t.Fatal("unsafe or clipped export review")
			}
		}
		text := strings.Join(lines, "\n")
		for _, part := range []string{"reader", "database-role", "Masked files", "Mask", "email", "New files", `/out/\x1b`, "csv", "65536", `\u00e9\\n`, "FROM orders"} {
			if !strings.Contains(text, part) || strings.Contains(text, "unmasked") {
				t.Fatalf("incomplete export review, missing %q: %s", part, text)
			}
		}
	}
}

func TestApprovalView(t *testing.T) {
	const hostile = "\x1b]52;c;fake\a\x1b[2J\r\u202e\u200b\x9b\nEnter approve once"
	var decisions []bool
	request := func() *Request {
		r := &Request{decide: func(v bool) { decisions = append(decisions, v) }}
		r.Tool = "run_report"
		r.Profile = hostile
		r.SQL = "SELECT 'é" + hostile + "' AS \"word\""
		r.Report = "orders"
		r.Params = []string{"p=" + hostile}
		r.Masks = []string{"m" + hostile}
		r.Directory = "/out/" + hostile
		r.Formats = []string{"csv"}
		r.Deadline = time.Now().Add(time.Minute)
		return r
	}
	m := &View{Colors: true}
	key := func(code rune) { m.Update(tea.KeyPressMsg{Code: code}) }
	first, second := request(), request()
	m.Update(Event{first, false})
	m.Update(Event{second, false})
	for _, size := range [][2]int{{1, 1}, {31, 10}, {32, 5}, {32, 6}, {44, 8}, {80, 10}} {
		w, h := size[0], size[1]
		m.Update(tea.WindowSizeMsg{Width: w, Height: h})
		key('a')
		key(tea.KeyEnter)
		if len(decisions) != 0 {
			t.Fatal("approved hidden content")
		}
		for {
			lines := strings.Split(m.View().Content, "\n")
			if len(lines) > h {
				t.Fatal("overflow height")
			}
			for _, line := range lines {
				if ansi.StringWidth(line) > w || strings.ContainsAny(ansi.Strip(line), "\x1b\r\a\u202e\u200b\x9b") || strings.Contains(line, "\x1b]52") || strings.Contains(line, "\x1b[2J") {
					t.Fatalf("unsafe terminal row or width %d: %q", w, line)
				}
			}
			offset := m.offset
			key(tea.KeyPgDown)
			if offset == m.offset {
				break
			}
		}
	}
	text := strings.Join(m.lines, "\n")
	for _, want := range []string{"\x1b[", `\x1b`, `\u202e`, `\u200b`, "Target", "Environment", "Bind", "Mask", "New files", "SQL"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in review", want)
		}
	}
	key('a')
	if !m.armed {
		t.Fatal("expected confirmation")
	}
	m.Update(Event{first, true})
	key(tea.KeyEnter)
	if len(decisions) != 0 || m.pending[0] != second {
		t.Fatal("stale confirmation approved another operation")
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 60})
	m.Update(Event{request(), false})
	key('a')
	key(tea.KeyTab)
	key(tea.KeyEnter)
	if len(decisions) != 0 {
		t.Fatal("confirmation survived tab")
	}
	key('r')
	key('a')
	key(tea.KeyEnter)
	if len(decisions) != 2 || decisions[0] || !decisions[1] || len(m.pending) != 0 {
		t.Fatal("wrong decision")
	}
}
