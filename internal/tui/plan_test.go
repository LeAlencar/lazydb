package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

type planTestBackend struct {
	db.Backend
	driver string
	read   func(context.Context, string) (*db.QueryResult, error)
}

func (b planTestBackend) Driver() string { return b.driver }
func (b planTestBackend) ReadQuery(ctx context.Context, sql string, _ int) (*db.QueryResult, error) {
	return b.read(ctx, sql)
}

func TestPlanViewerPostgres(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	key(":")
	m.queryeditor.SetQuery("SELECT 1;")
	raw := `[{"Plan":{"Node Type":"Append","Total Cost":500.00,"Plan Rows":2,"Plans":[
	  {"Node Type":"Sort","Plans":[{"Node Type":"Result","Total Cost":1}]},
	  {"Node Type":"Limit","Plans":[
	    {"Node Type":"Index Scan","Relation Name":"東京","Index Name":"city","Total Cost":260.10,
	     "Plan Rows":3,"Filter":"\u001b[31m\n` + strings.Repeat("São Paulo é 👩‍💻 東京 ", 30) + `END"},
	    {"Node Type":"Seq Scan","Plan Rows":9007199254740993}
	  ]}
	]}}]`
	reads := 0
	m.pool = planTestBackend{m.pool, "postgres", func(_ context.Context, sql string) (*db.QueryResult, error) {
		reads++
		if sql != "EXPLAIN (FORMAT JSON, COSTS TRUE) SELECT 1" {
			t.Fatalf("unexpected SQL %q", sql)
		}
		return &db.QueryResult{Rows: [][]string{{raw}}}, nil
	}}
	key(tea.KeyF4)
	checkCues(t, m, panelQuery, "Estimated plan", "> - Append", "n/N high", "enter", "esc")
	p := m.dialog.plan
	key(tea.KeyRight, tea.KeyLeft, "j", tea.KeySpace)
	if p.cursor != 2 || len(p.visible) != 3 || !p.folded[1] || !p.folded[3] {
		t.Fatal("folding moved focus or left descendants visible")
	}
	key("n")
	if p.visible[p.cursor] != 4 || p.folded[3] || !p.folded[1] {
		t.Fatal("jump did not reveal only the high-cost path")
	}
	frame := checkFrame(t, m, 128, 22)
	for _, cue := range []string{"Index Scan on 東京", "!260.10", "Costs include children", "␛[31m↵", "Operator #5"} {
		if !strings.Contains(frame, cue) {
			t.Errorf("missing %q\n%s", cue, frame)
		}
	}
	if strings.Contains(m.View().Content, "\x1b[31m") || strings.Contains(frame, "Result") {
		t.Fatal("control character or folded descendant escaped into plan")
	}
	key("n", tea.KeyEnter)
	checkCues(t, m, panelQuery, "Operator #6", "Seq Scan", "!9007199254740993", "esc back")
	key(tea.KeyEscape, "n")
	if p.cursor != 0 {
		t.Fatal("expected next high estimate to wrap")
	}
	key("NN", tea.KeyEnter, tea.KeyEnd)
	if frame := checkFrame(t, m, 32, 12); !strings.Contains(frame, "END") || strings.Contains(frame, "Append") {
		t.Fatal("full operator did not scroll independently", frame)
	}
	if frame := checkFrame(t, m, 144, 44); !strings.Contains(frame, "END") {
		t.Fatal("stale detail offset after resize", frame)
	}
	key(tea.KeyEscape, tea.KeyLeft)
	if p.visible[p.cursor] != 3 || p.folded[3] {
		t.Fatal("left from a child did not select parent")
	}
	key("hl", tea.KeyRight)
	if p.visible[p.cursor] != 4 {
		t.Fatal("right did not expand then enter first child")
	}
	key("q")
	if reads != 1 || m.dialog != nil || m.queryeditor.SQL() != "SELECT 1;" {
		t.Fatal("navigation replanned or changed the draft")
	}
}

func TestPlanViewerSQLiteWideAndDeep(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	rows := [][]string{{"1", "0", "0", "COMPOUND QUERY"}}
	for i := 2; i <= 150; i++ {
		rows = append(rows, []string{fmt.Sprint(i), "1", "0", fmt.Sprintf("SCAN 東京%d", i)})
	}
	for i := 151; i <= 190; i++ {
		rows = append(rows, []string{fmt.Sprint(i), fmt.Sprint(i - 1), "0", "SUBQUERY"})
	}
	rows = append(rows, []string{"191", "190", "0", "SEARCH café USING COVERING INDEX ix (name=?)"})
	m.pool = planTestBackend{m.pool, "sqlite", func(_ context.Context, sql string) (*db.QueryResult, error) {
		return &db.QueryResult{Rows: rows, Truncated: true}, nil
	}}
	key(tea.KeyF4)
	p := m.dialog.plan
	page := m.planLayout().rows
	key(tea.KeyPgDown)
	if p.cursor != page {
		t.Fatalf("page moved to %d, want %d", p.cursor, page)
	}
	key(tea.KeyPgUp, tea.KeySpace)
	checkCues(t, m, panelMain, "> + COMPOUND QUERY", "190 hidden", "Truncated", "incomplete plan", "esc")
	key("n")
	checkCues(t, m, panelMain, "SCAN 東京2", "Full scan", "Operator #2")
	key(tea.KeyEnd)
	checkCues(t, m, panelMain, "SEARCH café", "Operator #191", "191/191")
	key(tea.KeyEnter)
	for _, size := range [][2]int{{32, 12}, {80, 24}, {144, 44}} {
		frame := checkFrame(t, m, size[0], size[1])
		if !strings.Contains(frame, "INDEX ix") || !strings.Contains(frame, "Index or key search") || !strings.Contains(frame, "Truncated") ||
			strings.Contains(frame, "Cost") || strings.Contains(frame, "Rows") {
			t.Fatal(frame)
		}
	}
	key(tea.KeyEscape, "N")
	if p.visible[p.cursor] != 149 {
		t.Fatal("previous access should skip subquery operators")
	}
	key(tea.KeyHome, tea.KeyEscape)
	if m.dialog != nil || m.activePanel != panelMain {
		t.Fatal("did not return to browser")
	}
}

func TestPlanViewerReturnsToSplitDraft(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	checkFrame(t, m, 144, 44)
	key(controlKey('b'), "v", "SELECT 42", tea.KeyF5)
	left, right := m.sqlPanes()
	result := right.queryeditor.Results()
	const draft = "SELECT c.name, (SELECT sum(total) FROM orders o WHERE o.customer_id = c.customer_id) AS total FROM customers c;"
	m.queryeditor.SetQuery(draft)
	key(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	before := checkFrame(t, m, 144, 44)
	key(controlKey('k'), "explain query plan", tea.KeyEnter, tea.KeyDown, tea.KeySpace)
	if frame := checkFrame(t, m, 144, 44); !strings.Contains(frame, "1 hidden") || strings.Contains(frame, "orders_customer") {
		t.Fatal(frame)
	}
	key("n")
	if frame := checkFrame(t, m, 144, 44); !strings.Contains(frame, "orders_customer") || strings.Contains(frame, "SELECT 42") {
		t.Fatal(frame)
	}
	key(tea.KeyEnter, tea.KeyF5, tea.PasteMsg{Content: "lost"}, controlKey('b'), tea.KeyEscape)
	checkFrame(t, m, 32, 12)
	key(tea.KeyEscape)
	if after := checkFrame(t, m, 144, 44); before != after || m.dialog != nil || m.sqlBuffer != right || m.split.other != left ||
		result == nil || m.queryeditor.Results() != result || m.queryeditor.SQL() != draft || m.activePanel != panelQuery {
		t.Fatalf("changed split focus, selection, draft or results\n%s\n%s", before, after)
	}
}

func TestPlanViewerCancelAndMalformed(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	key(":")
	before := m.queryeditor.Results()
	started := make(chan struct{})
	m.pool = planTestBackend{m.pool, "postgres", func(ctx context.Context, _ string) (*db.QueryResult, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	cmd := step(m, tea.KeyPressMsg{Code: tea.KeyF4})
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	<-started
	key(tea.KeyEscape)
	m.pool = planTestBackend{m.pool, "postgres", func(_ context.Context, _ string) (*db.QueryResult, error) {
		return &db.QueryResult{Rows: [][]string{{`[{"Plan":{"Node Type":"Join","Plans":[{}]}}]`}}}, nil
	}}
	key(tea.KeyF4)
	drive(step(m, <-done))
	if frame := checkFrame(t, m, 80, 24); !strings.Contains(frame, "unexpected EXPLAIN result") || m.dialog.plan != nil {
		t.Fatal("late response replaced malformed-plan error", frame)
	}
	key(tea.KeyEscape)
	if m.dialog != nil || m.activePanel != panelQuery || m.queryeditor.Results() != before || m.queryeditor.SQL() != db.DemoQuery {
		t.Fatal("cancellation or malformed plan changed editor")
	}
}
