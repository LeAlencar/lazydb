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
	for _, args := range [][]string{
		{"activity"}, {"activity", "--json"}, {"activity", "--demo"}, {"activity", "extra"}, {"activity", "--timeout", "private_value"},
		{"activity", "--approvals"}, {"activity", "--approvals="}, {"activity", "--approvals", "private_value"},
		{"activity", "--approvals", "private_value", "--approvals", "private_value"}, {"mcp", "--demo", "--approvals", "private_value"},
	} {
		_, msg := run(t, "", 2, args...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private_value") || !strings.Contains(msg, "terminal input and output") {
			t.Fatal(msg)
		}
	}
	doc := readCommandHelp(t, "activity").Forms[0]
	if doc.Example != "lazydb activity" || len(doc.Flags) != 1 || doc.Flags["approvals"] == nil || doc.Outputs[0] != "terminal" {
		t.Fatal(doc)
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		out, _ := run(t, "", 0, "completion", shell)
		directory := "$pending == --approvals"
		if shell == "fish" {
			directory = "-l approvals -x -a '(__fish_complete_directories)'"
		}
		if !strings.Contains(out, "activity") || !strings.Contains(out, directory) {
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

func TestActivityTaskFocusAndWidths(t *testing.T) {
	t.Setenv("LAZYDB_REDUCE_MOTION", "1")
	now := time.Now()
	data := activityData{sessions: 2, now: now}
	first := activity.Record{ID: "grant-A", Task: "same", Target: "東京\n\x1b[2J", Tool: "run_report", Status: "active", Started: now}
	second := first
	second.ID = "grant-B"
	data.rows[grantsTab] = []activity.Record{first, second}
	call := activity.Record{ID: "call-A", Task: first.Task, GrantID: first.ID, Session: "one", Tool: "run_report", Status: activity.Review, Started: now}
	other := call
	other.ID, other.GrantID = "call-B", second.ID
	data.rows[reviewTab] = []activity.Record{other, call}
	result := call
	result.ID, result.Session, result.Status, result.Ended = "old-A", "two", "ok", now
	result.Receipt = activity.Receipt{Rows: 1000000, Files: 3, Masked: 1, Truncated: true}
	data.rows[recentTab] = []activity.Record{result}
	for _, colors := range []bool{false, true} {
		m := newActivityView(colors)
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
		m.Update(data)
		m.key("4")
		m.key("j")
		m.key("enter")
		if m.task == nil || m.selected() != call || len(m.task.rows) != 3 || strings.Contains(m.View().Content, "call-B") {
			t.Fatal("task mixed grants or missed another session", m.View().Content)
		}
		m.key("v")
		m.key("a")
		if m.detail != nil || m.confirm != nil || strings.Contains(m.View().Content, "approve once") {
			t.Fatal("monitor obtained approval controls")
		}
		m.key("c")
		if m.confirm == nil || m.confirm.row != call {
			t.Fatal("task cancellation did not target the selected call")
		}
		m.key("esc")
		m.key("home")
		m.key("r")
		if m.confirm == nil || m.confirm.row != first {
			t.Fatal("task grant controls lost")
		}
		updated := data
		updated.rows[grantsTab] = []activity.Record{second, first}
		updated.rows[grantsTab][1].Status = "expired"
		m.Update(updated)
		m.key("r")
		if m.confirm != nil || m.key("y") != nil || m.selected().Status != "expired" {
			t.Fatal("grant confirmation survived expiry")
		}
		m.key("end")
		for _, size := range [][2]int{{1, 1}, {27, 8}, {28, 8}, {32, 9}, {42, 10}, {50, 11}, {68, 12}, {80, 17}, {124, 25}} {
			w, h := size[0], size[1]
			m.Update(tea.WindowSizeMsg{Width: w, Height: h})
			view := m.View().Content
			if view != m.View().Content || !colors && strings.Contains(view, "\x1b") || strings.Contains(view, "\x1b[2J") {
				t.Fatal("unsafe or moving task", view)
			}
			if lines := strings.Split(view, "\n"); len(lines) > h {
				t.Fatal("overflow", size, view)
			} else {
				for _, line := range lines {
					if ansi.StringWidth(line) > w {
						t.Fatal("overflow", size, line)
					}
				}
			}
			if w >= 28 && (!strings.Contains(view, "1000000 rows") || !strings.Contains(view, "truncated") || !strings.Contains(view, "Esc back")) {
				t.Fatal("missing receipt or return key", size, view)
			}
		}
		m.key("esc")
		if m.task != nil || m.tab != reviewTab || m.selected() != call {
			t.Fatal("lost return focus")
		}
		m.key("enter")
		m.key("c")
		updated.rows[reviewTab] = []activity.Record{other}
		cancelled := call
		cancelled.Status, cancelled.Ended = "cancelled", now
		updated.rows[recentTab] = []activity.Record{result, cancelled}
		m.Update(updated)
		if m.confirm != nil || m.key("y") != nil || m.selected() != cancelled {
			t.Fatal("lost outcome or transferred confirmation")
		}
	}
}

func TestActivitySessionTask(t *testing.T) {
	m := newActivityView(false)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	data := activityData{now: time.Now()}
	one := activity.Record{ID: "call", Session: "sessionA1", Task: "MCP-sessio", Status: "ok"}
	two := one
	two.ID, two.Session = "other", "sessionA2"
	data.rows[recentTab] = []activity.Record{one, two}
	m.Update(data)
	m.key("3")
	m.key("enter")
	if len(m.task.rows) != 1 || m.selected() != one {
		t.Fatal("session grouped by display prefix")
	}
	data.rows[recentTab] = []activity.Record{two, one}
	m.Update(data)
	m.key("esc")
	if m.selected() != one {
		t.Fatal("new calls stole focus")
	}
	m.key("enter")
	data.rows[recentTab] = []activity.Record{two}
	m.Update(data)
	if len(m.task.rows) != 0 || !strings.Contains(m.View().Content, "No retained calls") {
		t.Fatal("task retained pruned history")
	}
}
