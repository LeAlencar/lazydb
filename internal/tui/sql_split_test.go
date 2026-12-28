package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
)

func TestSQLSplitPickerAndClose(t *testing.T) {
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	prefix := controlKey('b')
	checkFrame(t, m, 144, 40)
	first := m.sqlBuffer
	key(prefix, "a", "SELECT 2", prefix, "a", "SELECT 3")
	second, third := m.buffers[1], m.sqlBuffer
	palette := func(title, shortcut string) {
		t.Helper()
		key(controlKey('k'), title)
		if entries := m.matches(); len(entries) == 0 || entries[0].title != title || entries[0].detail != "ctrl+b "+shortcut {
			t.Fatalf("missing palette command %q", title)
		}
		key(tea.KeyEnter)
	}
	palette("Split SQL buffers", "v")
	if m.picker == nil || len(m.matches()) != 2 || m.matches()[0].tab != 0 || m.matches()[1].tab != 1 {
		t.Fatal("expected a choice of the two other buffers")
	}
	key(tea.KeyEscape)
	if m.sqlBuffer != third || m.split.other != nil {
		t.Fatal("cancel changed the layout")
	}
	key(prefix, "v", "draft 1", tea.KeyEnter)
	if l, r := m.sqlPanes(); l != third || r != first || m.sqlBuffer != first {
		t.Fatal("split did not pin the chosen pair")
	}
	palette("Move SQL divider left", "<")
	palette("Move SQL divider right", ">")
	palette("Collapse SQL split", "v")
	palette("Restore SQL split", "v")
	palette("Switch SQL pane", "tab")
	key(prefix, "[")
	if l, r := m.sqlPanes(); l != second || r != first || m.sqlBuffer != second {
		t.Fatal("selecting a third buffer changed the other pane")
	}
	key(prefix, "e", "draft 1", tea.KeyEnter)
	if l, r := m.sqlPanes(); l != second || r != first || m.sqlBuffer != first {
		t.Fatal("selecting the visible buffer duplicated it or exchanged sides")
	}
	key(tea.KeyF1)
	if help := ansi.Strip(strings.Join(m.helpLines(), "\n")); !strings.Contains(help, "SQL panes after ctrl+b") || !strings.Contains(help, "move divider") {
		t.Fatal("missing split shortcuts")
	}
	key(tea.KeyEscape)
	palette("Close SQL pane", "q")
	if m.sqlBuffer != second || m.split.other != nil || len(m.buffers) != 3 || first.queryeditor.Results() == nil {
		t.Fatal("closing a pane discarded a buffer or its results")
	}

	key(prefix, "v", "draft 3", tea.KeyEnter, prefix, "d")
	if m.dialog == nil || m.dialog.mode != closeBufferDialog {
		t.Fatal("dirty split buffer closed without confirmation")
	}
	key(tea.KeyEscape)
	if m.split.other != second || m.sqlBuffer != third || m.activePanel != panelQuery {
		t.Fatal("cancel changed the active pane")
	}
	queued := step(m, tea.KeyPressMsg{Code: tea.KeyF5})
	key(prefix, "d", controlKey('y'))
	drive(queued)
	if m.split.other != nil || m.sqlBuffer != second || len(m.buffers) != 2 || m.queryeditor.Results() != nil || first.queryeditor.ResultSQL() != db.DemoQuery {
		t.Fatal("closing a buffer lost its peer or directed a late submission to it")
	}
}

func TestSQLSplitMouse(t *testing.T) {
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	checkFrame(t, m, 150, 40)
	key(controlKey('b'), "v")
	left, right := m.sqlPanes()
	for i, b := range []*sqlBuffer{left, right} {
		b.queryeditor.SetQuery(strings.Repeat("-- wrapping\n", 30) + fmt.Sprintf("SELECT '東京%d'", i))
		data := &db.QueryResult{Columns: []string{"label", "name"}}
		for j := range 60 {
			data.Rows = append(data.Rows, []string{"👩‍💻", fmt.Sprintf("行%d-%02d", i, j)})
		}
		b.queryeditor, _ = b.queryeditor.Update(queryeditor.QueryResultMsg{Result: data})
		b.demoResults = false
	}
	cell := func(label string) tea.MouseClickMsg {
		t.Helper()
		frame := ansi.Strip(m.View().Content)
		for y, line := range strings.Split(frame, "\n") {
			if before, _, found := strings.Cut(line, label); found {
				return tea.MouseClickMsg{X: ansi.StringWidth(before), Y: y, Button: tea.MouseLeft}
			}
		}
		t.Fatalf("missing %q\n%s", label, frame)
		return tea.MouseClickMsg{}
	}
	click := cell("行0-02")
	key(tea.MouseWheelMsg{X: click.X, Y: click.Y, Button: tea.MouseWheelDown})
	if _, row := left.queryeditor.SelectedResult(); m.sqlBuffer != right || row != 1 || right.queryeditor.Browsing() {
		t.Fatal("wheel changed keyboard focus or scrolled the wrong pane")
	}
	key(cell("行0-02"), tea.KeyEnd)
	key(cell("行1-03"))
	if _, row, col := right.queryeditor.SelectedCell(); m.sqlBuffer != right || row != 3 || col != 1 {
		t.Fatal("right grid hit ignored its pane offset")
	}
	if _, row := left.queryeditor.SelectedResult(); row != 59 {
		t.Fatal("switching panes reset the other grid")
	}
	key(cell("SQL L"))
	if m.sqlBuffer != left || !m.queryeditor.Browsing() {
		t.Fatal("header click changed the selection or missed the pane")
	}
	grab := cell("↔")
	key(grab, tea.MouseMotionMsg{X: 1, Y: grab.Y, Button: tea.MouseLeft})
	if m.sqlDivider() != minSQLPane || m.sqlBuffer != left {
		t.Fatal("divider drag did not clamp at left edge")
	}
	key(tea.MouseMotionMsg{X: m.width, Y: grab.Y, Button: tea.MouseLeft}, tea.MouseReleaseMsg{Button: tea.MouseLeft})
	stop := m.sqlDivider()
	key(tea.MouseMotionMsg{X: 1, Button: tea.MouseLeft})
	if m.drag != noDivider || stop != m.width-m.leftWidth()-1-minSQLPane || m.sqlDivider() != stop {
		t.Fatal("divider drag did not clamp or stop at release")
	}
	click = cell("東京1")
	click.X++ // Second cell of the wide character.
	key(click, "X")
	if m.sqlBuffer != right || m.queryeditor.Browsing() || !strings.HasSuffix(m.queryeditor.SQL(), "'X東京1'") || !strings.HasSuffix(left.queryeditor.SQL(), "'東京0'") {
		t.Fatal("click did not land at the displayed SQL position")
	}
	key(cell("↔"))
	checkFrame(t, m, 32, 12)
	if m.drag != noDivider || m.sqlBuffer != right {
		t.Fatal("terminal resize left an active drag or changed focus")
	}
}

func TestSQLSplitDelayedRepliesAndCancel(t *testing.T) {
	m, drive := demoApp(t)
	m.relatedPreview = false
	key := bookmarkKeys(m, drive)
	prefix := controlKey('b')
	checkFrame(t, m, 144, 38)
	key(":", controlKey('r'), "SELECT 'one'")
	submitLeft := step(m, tea.KeyPressMsg{Code: tea.KeyF5})
	key(prefix, "v", "SELECT 'two'")
	left, right := m.sqlPanes()
	if right.queryeditor.Running() || m.hasRunningSQL() {
		t.Fatal("pairing buffers submitted a draft")
	}
	submitRight := step(m, tea.KeyPressMsg{Code: tea.KeyF5})
	key(prefix, tea.KeyTab, " -- edited", prefix, "<")
	runRight := step(m, submitRight())().(tea.BatchMsg)[0]
	runLeft := step(m, submitLeft())().(tea.BatchMsg)[0]
	nextRight := step(m, runRight())
	lateLeft := step(m, runLeft())()
	if left.cancelQuery == nil || right.cancelQuery == nil || m.sqlBuffer != left {
		t.Fatal("partial batches changed the active pane")
	}
	key(prefix, "v", controlKey('x'), prefix, "v")
	drive(step(m, lateLeft))
	if left.cancelQuery != nil || left.queryeditor.Results() != nil || right.cancelQuery == nil || m.running&sqlWork == 0 {
		t.Fatal("cancelled the wrong request or accepted a stale batch")
	}
	key(prefix, tea.KeyTab, prefix, "d")
	if m.dialog == nil || m.dialog.title != "SQL running" {
		t.Fatal("running buffer could be closed")
	}
	key(tea.KeyEscape, prefix, "q")
	if m.sqlBuffer != left || right.cancelQuery == nil || m.split.other != nil {
		t.Fatal("closing the pane interrupted the request")
	}
	origin := m.workspace
	m.addWorkspace("other")
	m.queryeditor.SetQuery("untouched")
	drive(nextRight)
	if !origin.unread || origin.hasRunningSQL() || m.queryeditor.SQL() != "untouched" || m.queryeditor.Results() != nil ||
		right.queryeditor.ResultSQL() != "SELECT 'two'" || right.queryeditor.Results().Rows[0][0] != "two" {
		t.Fatal("background result lost its owner")
	}
	key(prefix, "p", prefix, "v", tea.KeyEnter, prefix, ">", prefix, "n")
	if m.split.other != nil || m.queryeditor.SQL() != "untouched" {
		t.Fatal("split leaked to a second tab")
	}
	state := origin.split
	key(prefix, "p")
	if m.sqlBuffer != right || m.split != state || left.queryeditor.SQL() != "SELECT 'one' -- edited" {
		t.Fatal("tab switch lost split state")
	}
	key(tea.KeyF12)
	if m.split != state || m.sqlBuffer != right || right.queryeditor.Results() != nil || left.queryeditor.SQL() != "SELECT 'one' -- edited" {
		t.Fatal("reconnect changed the split or retained results")
	}
}

func TestSQLSplitProductionReview(t *testing.T) {
	m, drive := demoApp(t)
	m.production, m.relatedPreview = true, false
	key := bookmarkKeys(m, drive)
	prefix := controlKey('b')
	checkFrame(t, m, 136, 34)
	const selection = "SELECT '東京'"
	key(prefix, "v", "SELECT 42; ", selection)
	left, right := m.sqlPanes()
	for range []rune(selection) {
		key(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	}
	submit := step(m, tea.KeyPressMsg{Code: tea.KeyF6})
	key(prefix, tea.KeyTab, prefix, ">", prefix, "v", prefix, "v")
	drive(submit)
	if m.dialog != nil || m.hasRunningSQL() || right.review != selection || m.sqlBuffer != left ||
		!strings.Contains(ansi.Strip(m.View().Content), "Focus pane to review SQL") {
		t.Fatal("deferred confirmation ran SQL or took focus")
	}
	top, _ := m.panelHeights()
	key(tea.MouseClickMsg{X: m.width - 4, Y: top + 2, Button: tea.MouseLeft})
	key(prefix, tea.KeyTab, tea.MouseClickMsg{X: m.leftWidth() + 3, Y: top + 3, Button: tea.MouseLeft}, tea.KeyEnter)
	if m.dialog == nil || m.dialog.mode != runDialog || m.dialog.sql != selection || m.sqlBuffer != right || m.hasRunningSQL() {
		t.Fatal("review did not remain modal on the initiating pane")
	}
	key(tea.KeyEscape, prefix, tea.KeyTab, prefix, tea.KeyTab, tea.KeyF6)
	if m.dialog == nil || m.dialog.sql != selection {
		t.Fatal("focus or review changed the selected SQL")
	}
	key(controlKey('y'))
	if right.queryeditor.ResultSQL() != selection || left.queryeditor.ResultSQL() != db.DemoQuery || right.queryeditor.SQL() != "SELECT 42; "+selection {
		t.Fatal("confirmation ran the wrong statement or changed the peer")
	}
}

func TestSQLSplitTemplateReview(t *testing.T) {
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	prefix := controlKey('b')
	key(prefix, "v", "SELECT {{city:text}}")
	left, right := m.sqlPanes()
	submit := step(m, tea.KeyPressMsg{Code: tea.KeyF5})
	key(prefix, tea.KeyTab)
	drive(submit)
	if m.dialog != nil || m.sqlBuffer != left || right.review == "" || m.hasRunningSQL() {
		t.Fatal("parameter prompt followed focus")
	}
	key(prefix, tea.KeyTab)
	if m.dialog == nil || m.dialog.mode != bookmarkMode || m.sqlBuffer != right || m.hasRunningSQL() {
		t.Fatal("did not restore the parameter prompt on the original buffer")
	}
	key(tea.KeyEscape)
	if right.queryeditor.Running() || left.queryeditor.ResultSQL() != db.DemoQuery {
		t.Fatal("cancelling parameters changed results or left a pending run")
	}
}

func TestSQLSplitZoomAnimation(t *testing.T) {
	m := testApp(t)
	m.reducedMotion = false
	step(&m, controlKey('b'))
	typeText(&m, "v")
	focused := m.sqlBuffer
	settle := func(split bool) {
		t.Helper()
		for i := 0; i < 32 && m.animating; i++ {
			step(&m, animTickMsg{})
			frame := ansi.Strip(m.View().Content)
			if strings.Count(frame, "\n")+1 != m.height {
				t.Fatal("wrong frame height during zoom")
			}
			for _, line := range strings.Split(frame, "\n") {
				if ansi.StringWidth(line) != m.width {
					t.Fatalf("wrong frame width during zoom: %q", line)
				}
			}
		}
		if m.animating || (m.sqlDivider() > 0) != split || m.sqlBuffer != focused || m.activePanel != panelQuery {
			t.Fatal("zoom failed to settle on the expected pane")
		}
	}
	settle(false)
	step(&m, controlKey('f'))
	settle(true)
	step(&m, controlKey('f'))
	settle(false)
}
