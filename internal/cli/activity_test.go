package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/activity"
	"github.com/lealencar/lazydb/internal/config"
)

func TestActivityCLI(t *testing.T) {
	isolatedCLI(t)
	t.Setenv(activity.Environment, "")
	for _, args := range [][]string{{"activity"}, {"activity", "--json"}, {"activity", "--demo"}, {"activity", "extra"}, {"activity", "--timeout", "private_value"}} {
		_, msg := run(t, "", 2, args...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private_value") || !strings.Contains(msg, "terminal input and output") {
			t.Fatal(msg)
		}
	}
	doc := readCommandHelp(t, "activity").Forms[0]
	if doc.Example != "lazydb activity" || len(doc.Flags) != 0 || doc.Outputs[0] != "terminal" {
		t.Fatal(doc)
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		out, _ := run(t, "", 0, "completion", shell)
		if !strings.Contains(out, "activity") {
			t.Fatal("missing completion", shell)
		}
	}
	run(t, "", 0, "mcp", "--demo")
	cfg, _ := config.Path()
	dir := filepath.Join(filepath.Dir(cfg), "activity")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("unrequested activity records")
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("private_value"), 0600); err != nil {
		t.Fatal(err)
	}
	m := newActivityView(false)
	m.Update(tea.WindowSizeMsg{Width: 64, Height: 12})
	m.Update(m.Init()())
	if view := m.View().Content; !strings.Contains(view, "Activity store unavailable") || strings.Contains(view, "private_value") {
		t.Fatal(view)
	}
}

func TestActivityKeyboardAndWidths(t *testing.T) {
	t.Setenv("LAZYDB_REDUCE_MOTION", "1")
	now := time.Now()
	data := activityData{sessions: 2, now: now}
	for _, id := range []string{"ONE", "TWO", "THREE"} {
		data.rows[runningTab] = append(data.rows[runningTab], activity.Record{
			ID: id, Task: "ticket-77", Target: "東京\x1b[2J\n", Tool: "query", Status: activity.Running, Started: now.Add(-5 * time.Second), Expires: now.Add(time.Minute),
		})
	}
	for _, colors := range []bool{false, true} {
		m := newActivityView(colors)
		press := func(key rune) tea.Cmd { _, cmd := m.Update(tea.KeyPressMsg{Code: key}); return cmd }
		m.Update(data)
		for _, size := range [][2]int{{1, 1}, {23, 6}, {28, 8}, {40, 9}, {50, 12}, {64, 14}, {80, 12}, {100, 16}, {150, 30}} {
			w, h := size[0], size[1]
			m.Update(tea.WindowSizeMsg{Width: w, Height: h})
			press('c')
			view := m.View().Content
			if view != m.View().Content || !colors && strings.Contains(view, "\x1b") || strings.Contains(view, "\x1b[2J") {
				t.Fatalf("unstable or unsafe view %q", view)
			}
			lines := strings.Split(view, "\n")
			if len(lines) > h {
				t.Fatal(size, view)
			}
			for _, line := range lines {
				if ansi.StringWidth(line) > w {
					t.Fatal(size, line)
				}
			}
			if w >= 28 && (!strings.Contains(view, "Cancel request ONE?") || !strings.Contains(view, "y confirm")) {
				t.Fatal(size, view)
			}
			if w < 28 && m.confirm != nil {
				t.Fatal("invisible prompt")
			}
			press(tea.KeyEsc)
		}
		press(tea.KeyTab)
		if m.tab != grantsTab || !strings.Contains(m.View().Content, "No local grants") {
			t.Fatal(m.View().Content)
		}
		press(tea.KeyLeft)
		press(tea.KeyDown)
		press('c')
		if m.confirm == nil || m.confirm.row.ID != "TWO" {
			t.Fatal("did not select second request")
		}
		next := data
		next.rows[runningTab] = data.rows[runningTab][1:]
		m.Update(next)
		if m.selected().ID != "TWO" || m.confirm == nil {
			t.Fatal("lost selection during refresh")
		}
		next.rows[runningTab] = next.rows[runningTab][1:]
		m.Update(next)
		if m.confirm != nil || press('y') != nil || !strings.Contains(m.View().Content, "no action") {
			t.Fatal("confirmation moved to another request")
		}
		press('4')
		if !strings.Contains(m.View().Content, "No pending reviews") || press('q') == nil {
			t.Fatal("empty review or quit")
		}
	}
}
