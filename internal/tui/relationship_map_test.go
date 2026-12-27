package tui

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

func startRelationshipMap(t *testing.T, m *Model) tea.Cmd {
	t.Helper()
	step(m, controlKey('k'))
	typeText(m, "map")
	cmd := step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || m.picker == nil || m.picker.relationships == nil || !m.picker.loading {
		t.Fatal("palette did not start an asynchronous relationship lookup")
	}
	return cmd
}

func TestRelationshipMapExplicitOpenAndHistory(t *testing.T) {
	m, dispatch := demoApp(t)
	press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
	press('P')
	press('j')
	press('l')
	before := m.tableview.Bookmark()
	dispatch(startRelationshipMap(t, m))
	for _, key := range []rune{'l', 'h', tea.KeyTab, 'k', 'j', 'o', 'O'} {
		if step(m, tea.KeyPressMsg{Code: key}) != nil || len(m.back) != 0 || m.tableview.TableName() != "orders" {
			t.Fatalf("inspection ran a command or changed table on %q", key)
		}
	}
	press(tea.KeyEnter)
	data, _ := m.tableview.Record()
	if m.picker != nil || m.activePanel != panelMain || m.tableview.TableName() != "customers" || len(data.Data.Rows) != 5 || len(m.back) != 1 {
		t.Fatal("Enter must open the unfiltered parent table")
	}
	press(tea.KeyBackspace)
	if !reflect.DeepEqual(before, m.tableview.Bookmark()) {
		t.Fatal("lost selection or pin on return")
	}
	dispatch(bind(m.workspace, m.openTable(sidebar.TableSelectedMsg{Schema: "main", Table: "pending_orders"})))
	dispatch(startRelationshipMap(t, m))
	press(tea.KeyEnter)
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "No visible foreign keys") || m.tableview.TableName() != "pending_orders" {
		t.Fatal(view)
	}
}

func TestRelationshipMapRequestOwnership(t *testing.T) {
	m := activityApp(t)
	origin := m.workspace
	late := startRelationshipMap(t, m)()
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "Reading foreign keys") {
		t.Fatal(view)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if late.(tabMsg).msg.(response).owner.Err() == nil || m.running != 0 {
		t.Fatal("Esc did not cancel metadata work")
	}
	cmd := startRelationshipMap(t, m)
	p := m.picker
	step(m, late)
	if !p.loading || m.running != searchWork {
		t.Fatal("stale reply replaced the new request")
	}
	step(m, controlKey('b'))
	typeText(m, "n")
	step(m, cmd())
	if m.workspace == origin || m.picker != nil || p.loading || len(p.relationships.graph.Links) != 2 || !origin.unread {
		t.Fatal("reply escaped its originating tab")
	}
	m.activate(0)
	if m.picker != p || m.activePanel != panelMain {
		t.Fatal("map didn't stay on its tab")
	}
	step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "customers"})
	if m.picker != nil {
		t.Fatal("stale map survived a replacement selection")
	}
}

func TestRelationshipMapUnicodeAndCompositeKeys(t *testing.T) {
	m, dispatch := demoApp(t)
	dispatch(startRelationshipMap(t, m))
	p := m.picker.relationships
	root := p.center
	other := catalog.Name{Schema: "東京", Table: "客\n\x1b[31m👩‍💻Cafe\u0301"}
	cols, refs := []string{"tenant", "buyer", "city", "country", "客"}, []string{"org", "id", "code", "iso", "名前"}
	out := catalog.Relationship{Step: catalog.Step{From: root, To: other, Key: "fk_住所", Columns: cols, Targets: refs}, Cycle: true}
	in := catalog.Relationship{Step: catalog.Step{From: other, To: root, Key: out.Key, Columns: refs, Targets: cols, Reverse: true}, Cycle: true}
	self := catalog.Relationship{Step: catalog.Step{From: root, To: root, Key: "fk_self"}, Incomplete: true}
	links := []catalog.Relationship{out}
	for _, column := range cols {
		alternate := out
		alternate.Key = "fk_" + column
		links = append(links, alternate)
	}
	p.graph = catalog.RelationshipGraph{Partial: true, Truncated: true, Links: map[catalog.Name][]catalog.Relationship{
		root: append(links, self), other: {in},
	}}
	press := func(code rune) { step(m, tea.KeyPressMsg{Code: code}) }
	for _, w := range []int{32, 48, 67, 68, 100} {
		view := checkFrame(t, m, w, 12)
		for _, label := range []string{"Incomplete", "Limited", "cycle", "tenant → org", "tab 1/5"} {
			if !utf8.ValidString(view) || !strings.Contains(view, label) {
				t.Fatalf("missing %q at %d\n%s", label, w, view)
			}
		}
	}
	for range 4 {
		press(tea.KeyTab)
	}
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "客 → 名前") {
		t.Fatal(view)
	}
	press(tea.KeyRight)
	if p.center != other || !strings.Contains(checkFrame(t, m, 100, 24), "org ← tenant") {
		t.Fatal("lost raw table identity or reversed pairs")
	}
	press(tea.KeyLeft)
	if p.center != root || p.pair != 4 {
		t.Fatal("left lost pair selection")
	}
	press(tea.KeyEnd)
	press(tea.KeyRight)
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "7/7") || !strings.Contains(view, "self") ||
		!strings.Contains(view, "Incomplete column pairs") || len(p.trail) != 0 {
		t.Fatal(view)
	}
	press('k')
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "fk_客") {
		t.Fatalf("lost key identity while scrolling parallel relationships\n%s", view)
	}
}
