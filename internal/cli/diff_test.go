package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/rowdata"
)

func diffFile(t *testing.T, raw string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "snapshot")
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDiffOffline(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", "invalid://must-not-connect")
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("invalid config"), 0600); err != nil {
		t.Fatal(err)
	}
	const before = `{"columns":["v","id"],"rows":[[null,1],["old",2],["same",4]],"row_count":3}`
	const after = `[{"id":4,"v":"same"},{"v":"NULL","id":3},{"id":1,"v":""}]`
	const want = `{"columns":["v","id"],"key":["id"],"changed":[{"before":[null,"1"],"after":["","1"],"changed_columns":[0]}],"removed":[["old","2"]],"inserted":[["NULL","3"]],"unmatched_before":[],"unmatched_after":[],"unchanged_count":1,"row_count":3,"total_rows":3,"before_truncated":false,"after_truncated":false,"output_truncated":false,"truncated":false}`
	a, b := diffFile(t, before), diffFile(t, after)
	for _, tc := range []struct {
		input string
		args  []string
	}{
		{"", []string{"diff", a, b, "--key", "id", "--json"}},
		{before, []string{"diff", "-", b, "--key=id"}},
		{after, []string{"--format", "json", "diff", "--key", "id", a, "-"}},
	} {
		out, _ := run(t, tc.input, 0, tc.args...)
		if out != want+"\n" {
			t.Fatalf("unexpected diff %s", out)
		}
	}
	out, _ := run(t, "", 0, "diff", a, b, "--key", "id", "--format", "table")
	for _, s := range []string{"Change", "id (key)", `NULL → ""`, `"NULL"`, "1 changed · 1 removed · 1 inserted · 1 unchanged"} {
		if !strings.Contains(out, s) || strings.Contains(out, "same") {
			t.Fatalf("missing %q in %s", s, out)
		}
	}
}

func TestDiffHelp(t *testing.T) {
	out, _ := run(t, "", 0, "diff", "--help", "--json")
	var help struct {
		Diff struct {
			Offline bool
			Result  map[string]string
		}
		Flags map[string]any
	}
	if err := json.Unmarshal([]byte(out), &help); err != nil || !help.Diff.Offline || help.Flags["key"] == nil || help.Flags["interactive"] == nil {
		t.Fatal(out, err)
	}
	for _, field := range []string{"inserted", "removed", "changed", "truncated", "unmatched_before", "unmatched_after"} {
		if help.Diff.Result[field] == "" {
			t.Errorf("missing %s in diff guide", field)
		}
	}
	out, _ = run(t, "", 0, "diff", "--help")
	if !strings.Contains(out, "diff BEFORE AFTER --key COLUMN") || !strings.Contains(out, "--interactive") {
		t.Fatal(out)
	}
}

func TestDiffFormatsAndSafety(t *testing.T) {
	a := diffFile(t, "id,part,v\n1,x,a\n1,y,b\n")
	out, _ := run(t, "v,part,id\nb,y,1\nc,x,1\n", 0, "diff", a, "-", "--input", "csv", "--key", "id", "--key", "part")
	if !strings.Contains(out, `"key":["id","part"],"changed":[{"before":["1","x","a"],"after":["1","x","c"],"changed_columns":[2]}]`) || !strings.Contains(out, `"unchanged_count":1`) {
		t.Fatal(out)
	}
	b := diffFile(t, `{"id":null,"v":"NULL","extra\u001b":1}`)
	const data = `{"id":null,"v":"\u001b[31m\n","extra\u001b":null}`
	out, _ = run(t, data, 0, "diff", b, "-", "--input", "jsonl", "--key", "id", "--format", "table")
	if strings.ContainsAny(out, "\x1b\r") || strings.Contains(out, "'NULL'") || !strings.Contains(out, `"NULL" → "\x1b[31m\n"`) || !strings.Contains(out, "extra␛") {
		t.Fatal(out)
	}
	out, _ = run(t, data, 0, "diff", b, "-", "--input", "jsonl", "--key", "id", "--json")
	if !strings.Contains(out, `"after":[null,"\u001b[31m\n",null]`) {
		t.Fatal(out)
	}
}

func TestDiffLimitsAndIncompleteInputs(t *testing.T) {
	a := diffFile(t, `{"columns":["id"],"rows":[]}`)
	var data strings.Builder
	data.WriteString("[")
	for i := range defaultLimit + 1 {
		if i != 0 {
			data.WriteByte(',')
		}
		fmt.Fprintf(&data, `{"id":%d}`, i)
	}
	data.WriteString("]")
	out, _ := run(t, data.String(), 0, "diff", a, "-", "--key", "id", "--format", "table")
	if !strings.Contains(out, "output truncated (200 of 201)") || strings.Contains(out, `"200"`) {
		t.Fatal(out)
	}
	out, _ = run(t, data.String(), 0, "diff", a, "-", "--key", "id", "--json")
	var d rowdata.Diff
	if err := json.Unmarshal([]byte(out), &d); err != nil || d.Truncated || len(d.Inserted) != 201 {
		t.Fatal(out, err)
	}
	const partial = `{"columns":["id"],"rows":[[1],[2]],"truncated":true}`
	out, _ = run(t, partial, 0, "diff", "-", a, "--key", "id", "--limit", "1", "--json")
	if err := json.Unmarshal([]byte(out), &d); err != nil || !d.Truncated || !d.BeforeTruncated || d.AfterTruncated || !d.OutputTruncated || len(d.Removed) != 1 || d.TotalRows != 2 {
		t.Fatal(out, err)
	}
	out, _ = run(t, partial, 0, "diff", diffFile(t, `[{"id":3}]`), "-", "--key", "id", "--format", "table")
	if !strings.Contains(out, "after truncated") || !strings.Contains(out, "1 unmatched") || !strings.Contains(out, "0 removed") {
		t.Fatal(out)
	}
}

func TestDiffErrors(t *testing.T) {
	a := diffFile(t, `[{"id":1}]`)
	for _, args := range [][]string{
		{"diff"}, {"diff", a, a}, {"diff", a, "-", "extra", "--key", "id"}, {"diff", "-", "-", "--key", "id"},
		{"render", "--key", "id"}, {"query", "--interactive"}, {"diff", a, a, "--key", "id", "--interactive"},
		{"diff", a, a, "--key", "id", "--interactive", "--json"}, {"diff", a, a, "--key", "id", "--format", "csv", "--json"},
		{"diff", a, a, "--key", "id", "--timeout", "3s"}, {"diff", a, a, "--key", "id", "--file", a},
		{"diff", a, a, "--key", "id", "--demo"}, {"diff", a, a, "--key", "id", "--conn", "private"},
		{"diff", a, a, "--key", "id", "--dsn", "private"}, {"diff", a, a, "--key", "id", "--sqlite", "private"},
		{"diff", a, a, "--key", "id", "--input", "private"}, {"diff", a, a, "--key", "id", "--limit", "0"},
	} {
		_, msg := run(t, "", 2, args...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Errorf("%v: %s", args, msg)
		}
	}
	for _, input := range []string{`[{"id":0},{"id":"private"},{"id":"private"}]`, `[{"id":1},{"id":"private"}bad]`} {
		_, msg := run(t, input, 2, "diff", "-", a, "--key", "id", "--limit", "1", "--json")
		if !json.Valid([]byte(msg)) || !strings.Contains(msg, "before:") || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	_, msg := run(t, "", 1, "diff", a, filepath.Join(t.TempDir(), "private"), "--key", "id", "--json")
	if !json.Valid([]byte(msg)) || !strings.Contains(msg, "after:") || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
	_, msg = run(t, strings.Repeat("x", rowdata.MaxBytes+1), 2, "diff", a, "-", "--key", "id", "--json")
	if !strings.Contains(msg, "after: row data exceeds") {
		t.Fatal(msg)
	}
}

func TestInteractiveDiff(t *testing.T) {
	data := &db.QueryResult{
		Columns: []string{"Change", "id (key)", "city"},
		Rows:    [][]string{{"changed", "1", "東京 → Belém"}, {"removed", "2", "Oslo"}, {"inserted", "3", "Lisboa"}},
	}
	m := newDiffView(data, "after truncated · 1 changed · 1 removed · 1 inserted")
	resize := func(w, h int) {
		model, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
		m = model.(diffView)
		v := m.View()
		lines := strings.Split(v.Content, "\n")
		if !v.AltScreen || len(lines) > h {
			t.Fatalf("height %d: %q", h, v.Content)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > w {
				t.Fatalf("width %d: %q", w, line)
			}
		}
	}
	press := func(code rune) tea.Cmd {
		model, cmd := m.Update(tea.KeyPressMsg{Code: code})
		m = model.(diffView)
		return cmd
	}
	resize(8, 2)
	resize(24, 5)
	if !strings.Contains(m.View().Content, "after truncated") {
		t.Fatal(m.View().Content)
	}
	press(tea.KeyDown)
	press(tea.KeyRight)
	if r, c := m.grid.Cursor(); r != 1 || c != 1 {
		t.Fatal(r, c)
	}
	press(tea.KeyPgDown)
	press('l')
	resize(70, 12)
	if got, ok := m.grid.Selected(); !ok || got != "Lisboa" {
		t.Fatal(got)
	}
	press(tea.KeyEnter)
	if !m.grid.Detail() || !strings.Contains(ansi.Strip(m.View().Content), "Lisboa") {
		t.Fatal(m.View().Content)
	}
	resize(24, 5)
	press(tea.KeyLeft)
	press('/')
	press('i')
	press('d')
	press(tea.KeyEnter)
	if r, c := m.grid.Cursor(); r != 1 || c != 1 || !m.grid.Detail() || !strings.Contains(ansi.Strip(m.View().Content), "Row 2 · #2 id") {
		t.Fatal("diff record lost field", m.View().Content)
	}
	press(tea.KeyEnter)
	press(tea.KeyHome)
	resize(70, 12)
	if !strings.Contains(ansi.Strip(m.View().Content), "東京 → Belém") {
		t.Fatal(m.View().Content)
	}
	if cmd := press('q'); cmd == nil {
		t.Fatal("quit key ignored")
	}
}
