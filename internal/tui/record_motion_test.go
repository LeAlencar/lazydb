package tui

import (
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

// Run the normal demo commands, holding back the page so input can overtake it.
func recordPage(t *testing.T, m *Model, code rune) tabMsg {
	t.Helper()
	replies := tabReplies(step(m, tea.KeyPressMsg{Code: code}))
	if len(replies) != 3 {
		t.Fatalf("expected only page, metadata and count; got %d requests", len(replies))
	}
	var page tabMsg
	for _, reply := range replies {
		if _, ok := reply.msg.(response).msg.(tableMsg); ok {
			page = reply
		} else if step(m, reply) != nil {
			t.Fatal("metadata or count scheduled extra work")
		}
	}
	if page.tab == nil || m.recordMove.marker() != "" || !m.tableview.Loading() {
		t.Fatal("movement started before the page arrived")
	}
	return page
}

func TestRecordMotionReversal(t *testing.T) {
	m, dispatch := configuredApp(t, &config.Config{Appearance: config.Appearance{RelatedPreview: new(false)}}, db.DemoDSN)
	m.reducedMotion = false
	typeText(m, "Pjl")
	original := m.tableview.Bookmark()
	late := recordPage(t, m, 'o')
	back := recordPage(t, m, tea.KeyBackspace)
	if step(m, late) != nil || !m.tableview.Loading() {
		t.Fatal("late parent interrupted a return")
	}
	tick := step(m, back)
	if tick == nil || !strings.Contains(m.recordMove.marker(), "←") || !reflect.DeepEqual(m.tableview.Bookmark(), original) {
		t.Fatal("return did not land on the original cell immediately")
	}
	parent := step(m, recordPage(t, m, 'o'))
	g, _ := m.tableview.Record()
	if parent == nil || !strings.Contains(m.recordMove.marker(), "→") || len(g.Data.Rows) != 1 || g.Data.Rows[0][1] != "João" {
		t.Fatal("incorrect parent")
	}
	before := m.recordMove
	if step(m, tick()) != nil || m.recordMove != before {
		t.Fatal("queued reverse frame advanced the new move")
	}
	dispatch(step(m, tea.KeyPressMsg{Code: 'O'}))
	child := step(m, recordPage(t, m, tea.KeyEnter))
	g, _ = m.tableview.Record()
	if child == nil || len(g.Data.Rows) != 2 || g.Data.Rows[0][0] != "102" || g.Data.Rows[1][0] != "107" {
		t.Fatal("incorrect child page")
	}
	typeText(m, "j")
	if step(m, parent()) != nil || step(m, child()) != nil || m.recordMove != nil || m.tableview.Bookmark().Row != 1 {
		t.Fatal("input did not interrupt the move or a stale frame moved the cursor")
	}
}

func TestRecordMotionClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := testApp(t)
		m.reducedMotion = false
		m.focus(panelMain)
		m.tableview.SetLoading("main", "orders")
		m.tableview.SetData(&db.QueryResult{Columns: []string{"id"}, Rows: [][]string{{"102"}}})
		m.layout()
		for _, back := range []bool{false, true} {
			start := time.Now()
			cmd := bind(m.workspace, m.advanceRecordMove(&recordMove{back: back}))
			arrow, delta := "→", 1
			if back {
				arrow, delta = "←", -1
			}
			last := -1
			for i := range recordFrames {
				header := strings.Split(ansi.Strip(m.View().Content), "\n")[1]
				x := strings.Index(header, arrow)
				if x < 0 || (i > 0 && x != last+delta) || cmd == nil {
					t.Fatalf("frame %d: %q", i, header)
				}
				last = x
				msg := cmd().(tabMsg)
				if msg.tab != m.workspace || msg.msg != m.recordMove {
					t.Fatal("expected a single timer for this frame")
				}
				cmd = step(&m, msg)
			}
			if cmd != nil || m.recordMove != nil || time.Since(start) != recordFrames*recordStep {
				t.Fatal("movement did not stop on time")
			}
		}
		cmd := bind(m.workspace, m.advanceRecordMove(&recordMove{}))
		time.Sleep(2 * recordStep)
		cmd = step(&m, cmd())
		if cmd == nil || m.recordMove.frame != 2 {
			t.Fatal("did not skip a missed frame")
		}
		time.Sleep(time.Second)
		if step(&m, cmd()) != nil || m.recordMove != nil {
			t.Fatal("late timer replayed missed frames")
		}
	})
}

func TestRecordMotionTabAndReducedMotion(t *testing.T) {
	m := activityApp(t)
	if cmd := step(m, recordPage(t, m, 'o')); cmd != nil || m.recordMove != nil {
		t.Fatal("reduced motion scheduled a frame")
	}
	m.reducedMotion = false
	origin := m.workspace
	tick := step(m, recordPage(t, m, tea.KeyBackspace))
	m.activate(1)
	if step(m, tick()) != nil || origin.recordMove != nil || origin.unread || m.recordMove != nil {
		t.Fatal("a timer survived a switch or changed tab activity")
	}
	m.activate(0)
	page := recordPage(t, m, 'o')
	m.activate(1)
	if step(m, page) != nil || origin.recordMove != nil || !origin.unread || m.tableview.TableName() != "" {
		t.Fatal("background completion scheduled motion or changed the active tab")
	}
	m.activate(0)
	if m.tableview.TableName() != "customers" || m.recordMove != nil {
		t.Fatal("activation replayed a background move")
	}
}

func TestRecordMotionSelfReference(t *testing.T) {
	m, _ := demoApp(t)
	m.relatedPreview, m.reducedMotion = false, false
	m.tableview.SetForeignKeys([]db.ForeignKey{{Schema: "main", Table: "orders", Columns: []string{"id"}, References: []string{"id"}}}, nil)
	typeText(m, "j")
	page := recordPage(t, m, 'o')
	if strings.Contains(ansi.Strip(m.tableview.View()), "101") {
		t.Fatal("source page visible while following a self-reference")
	}
	if step(m, page) == nil {
		t.Fatal("missing move")
	}
	g, _ := m.tableview.Record()
	if len(g.Data.Rows) != 1 || g.Data.Rows[0][0] != "102" {
		t.Fatal("wrong self-reference")
	}
	page = recordPage(t, m, tea.KeyBackspace)
	if strings.Contains(ansi.Strip(m.tableview.View()), "102") {
		t.Fatal("source page visible while returning from a self-reference")
	}
	step(m, controlKey('x'))
	if step(m, page) != nil || m.recordMove != nil || m.tableview.DataActive() {
		t.Fatal("a cancelled return completed")
	}
}

func TestRecordMotionMissingReturnTarget(t *testing.T) {
	m, dispatch := configuredApp(t, &config.Config{Appearance: config.Appearance{RelatedPreview: new(false)}}, db.DemoDSN)
	typeText(m, "j")
	dispatch(step(m, tea.KeyPressMsg{Code: 'o'}))
	m.reducedMotion = false
	page := recordPage(t, m, tea.KeyBackspace)
	// Another client replaced the row while the user was viewing its parent.
	page.msg.(response).msg.(tableMsg).result.Rows[1][0] = "999"
	if step(m, page) != nil || m.recordMove != nil || m.tableview.DataActive() {
		t.Fatal("a missing record selected a replacement or scheduled motion")
	}
	if frame := ansi.Strip(m.View().Content); !strings.Contains(frame, "Previous record unavailable") || strings.Contains(frame, "999") {
		t.Fatal(frame)
	}
	refresh := step(m, tea.KeyPressMsg{Code: 'r'})
	dispatch(step(m, refresh()))
	if !m.tableview.DataActive() || m.recordMove != nil {
		t.Fatal("explicit reload did not resume normal browsing")
	}
}
