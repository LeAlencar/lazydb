package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

func diagramApp(t *testing.T) (*Model, func(tea.Cmd)) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "shop.db")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	conn := config.Connection{Driver: "sqlite", Name: "shop", Database: file}
	pool, err := db.Open(t.Context(), conn.DSN(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, sql := range []string{
		"CREATE TABLE regions (code TEXT PRIMARY KEY)",
		"CREATE TABLE customers (org, id, region REFERENCES regions, first_order REFERENCES orders, PRIMARY KEY(org, id))",
		"CREATE TABLE orders (id INTEGER PRIMARY KEY, parent REFERENCES orders, tenant, billing, shipping, FOREIGN KEY(tenant, billing) REFERENCES customers, FOREIGN KEY(tenant, shipping) REFERENCES customers)",
		"CREATE TABLE items (id INTEGER PRIMARY KEY, order_id REFERENCES orders)",
	} {
		if _, err := pool.ExecuteQuery(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &config.Config{Appearance: config.Appearance{Theme: "dark", RelatedPreview: new(false)}}
	m, dispatch := configuredApp(t, cfg, conn.DSN())
	dispatch(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "orders"}))
	step(m, controlKey('k'))
	typeText(m, "diagram")
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	if m.picker == nil || m.picker.relationships == nil || !m.picker.relationships.diagram || m.picker.loading {
		t.Fatal("diagram command did not load the graph")
	}
	return m, dispatch
}

func TestRelationshipDiagramLayout(t *testing.T) {
	m, _ := diagramApp(t)
	frame := func(w, h int) {
		t.Helper()
		size := tea.WindowSizeMsg{Width: w, Height: h}
		step(m, size)
		path := filepath.Join("testdata", "layout", fmt.Sprintf("%dx%d-diagram.golden", w, h))
		checkLayoutSnapshot(t, path, size, m.View().Content)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyTab})
	frame(96, 30)
	step(m, tea.KeyPressMsg{Code: tea.KeyDown})
	frame(80, 24)
	frame(32, 12)
}

func TestRelationshipDiagramNavigation(t *testing.T) {
	m, dispatch := diagramApp(t)
	p := m.picker.relationships
	start := m.tableview.Bookmark()
	press := func(key rune) {
		t.Helper()
		if step(m, tea.KeyPressMsg{Code: key}) != nil || m.picker == nil || m.currentTable().Table != "orders" || len(m.back) != 0 {
			t.Fatalf("diagram key %q started work or changed the browser", key)
		}
	}
	view := func(labels ...string) {
		t.Helper()
		frame := ansi.Strip(m.View().Content)
		for _, label := range labels {
			if !strings.Contains(frame, label) {
				t.Fatalf("missing %q\n%s", label, frame)
			}
		}
	}
	view("1/6", "tenant → org", "cycle", "tab 1/2", "main.regions")
	press(tea.KeyTab)
	view("shipping → id", "tab 2/2")
	before := p.mapPosition
	press('i')
	view("Foreign key", "Table       main.orders", "References  main.customers", "tenant → org", "shipping → id")
	press(tea.KeyEscape)
	if p.mapPosition != before || m.dialog != nil {
		t.Fatal("inspecting moved the selection")
	}
	press('l')
	view("main.customers → main.regions", "region → code")
	press('h')
	if p.mapPosition != before {
		t.Fatal("back lost the diagram selection or composite pair")
	}
	press('j')
	view("2/6", "region → code", "main.customers → main.regions", "tenant, shipping", "tenant, billing", "More below")
	deep := p.mapPosition
	press('d')
	view("Relationship map", "region → code")
	press('d')
	if p.mapPosition != deep {
		t.Fatal("toggling views moved the cursor")
	}
	press(tea.KeyPgDown)
	view("6/6", "main.orders ← main.items", "id ← order_id", "More above")
	press('i')
	view("Table       main.items", "References  main.orders", "order_id → id")
	press(tea.KeyEscape)
	press(tea.KeyRight)
	press('j')
	press('j')
	view("main.customers → main.regions", "region → code", "━━━→")
	press(tea.KeyBackspace)
	view("6/6", "main.orders ← main.items")
	press(tea.KeyPgUp)
	view("2/6")
	press(tea.KeyHome)
	press('j')
	press('j')
	press(tea.KeyTab)
	view("3/6", "billing → id", "fk_1")
	press('j')
	view("4/6", "self", "parent → id")
	press(tea.KeyRight)
	if len(p.trail) != 0 {
		t.Fatal("re-centering a self edge grew the trail")
	}
	press(tea.KeyEnd)
	press('k')
	view("5/6", "id ← first_order", "cycle")
	press(tea.KeyHome)
	press('j')
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	if m.picker != nil || m.currentTable().Table != "regions" || len(m.back) != 1 {
		t.Fatal("Enter did not open the second-hop target")
	}
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyBackspace}))
	if m.currentTable().Table != "orders" || !reflect.DeepEqual(m.tableview.Bookmark(), start) {
		t.Fatal("browser did not restore the previous selection")
	}
}

// All row and query methods panic. The error must never reach the display.
type unavailableKeys struct{ db.Backend }

func (unavailableKeys) Driver() string   { return "test" }
func (unavailableKeys) Database() string { return "shop" }
func (unavailableKeys) ListForeignKeys(context.Context, string, string) ([]db.ForeignKey, error) {
	return nil, errors.New("private driver error")
}

func TestRelationshipDiagramUnavailable(t *testing.T) {
	m, dispatch := demoApp(t)
	pool := m.pool
	defer func() { m.pool = pool }()
	m.pool = unavailableKeys{}
	for _, want := range []string{"Incomplete metadata", "Table unavailable"} {
		step(m, controlKey('k'))
		typeText(m, "diagram")
		dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
		frame := checkFrame(t, m, 32, 12)
		if !strings.Contains(frame, want) || strings.Contains(frame, "private") {
			t.Fatal(frame)
		}
		for _, key := range []rune{'j', tea.KeyRight, tea.KeyEnter} {
			if step(m, tea.KeyPressMsg{Code: key}) != nil || m.picker == nil {
				t.Fatal("empty diagram accepted navigation")
			}
		}
		step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
		m.sidebar.SetSchemas(nil)
	}
}

func TestRelationshipDiagramASCIIAndResize(t *testing.T) {
	m, dispatch := configuredApp(t, &config.Config{Appearance: config.Appearance{Icons: new(false)}}, db.DemoDSN)
	dispatch(startRelationshipMap(t, m))
	step(m, tea.KeyPressMsg{Code: 'd'})
	p := m.picker.relationships
	if frame := checkFrame(t, m, 80, 24); !strings.Contains(frame, "+===>+") || !strings.Contains(frame, "customer_id > customer_id") {
		t.Fatal(frame)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyRight})
	if frame := checkFrame(t, m, 80, 24); !strings.Contains(frame, "+<===+") {
		t.Fatal(frame)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyLeft})
	root := p.center
	other := catalog.Name{Schema: "東京", Table: "客\n\x1b[31m" + strings.Repeat("👩‍💻Cafe\u0301", 20)}
	col := strings.Repeat("営業👩‍💻", 14) + "_end"
	out := catalog.Relationship{Step: catalog.Step{From: root, To: other, Key: "fk_住所", Columns: []string{col}, Targets: []string{col}}}
	self := catalog.Relationship{Step: catalog.Step{From: other, To: other, Key: "fk_self"}, Incomplete: true}
	p.graph = catalog.RelationshipGraph{Partial: true, Truncated: true, Links: map[catalog.Name][]catalog.Relationship{
		root: {out}, other: {self},
	}}
	for _, size := range [][2]int{{32, 12}, {67, 30}, {68, 15}, {68, 16}, {80, 24}, {145, 40}} {
		frame := checkFrame(t, m, size[0], size[1])
		if !utf8.ValidString(frame) || !strings.Contains(frame, "東京.客↵␛") || !strings.Contains(frame, "Incomplete / Limited") || !strings.Contains(frame, "esc close") {
			t.Fatal(frame)
		}
	}
	step(m, tea.KeyPressMsg{Code: 'i'})
	checkFrame(t, m, 32, 12)
	step(m, tea.KeyPressMsg{Code: tea.KeyEnd})
	if frame := checkFrame(t, m, 32, 12); !strings.Contains(frame, "_end") {
		t.Fatalf("could not scroll to the end of the wrapped identifier\n%s", frame)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	step(m, tea.KeyPressMsg{Code: tea.KeyEnd})
	for _, size := range [][2]int{{32, 12}, {80, 24}} {
		frame := checkFrame(t, m, size[0], size[1])
		if !strings.Contains(frame, "Incomplete column pairs") || !strings.Contains(frame, "self") || p.center != other {
			t.Fatal(frame)
		}
	}
}
