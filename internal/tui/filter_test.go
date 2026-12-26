package tui

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
)

func TestFilterRangesSetsAndRemoval(t *testing.T) {
	m, dispatch := demoApp(t)
	press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
	prevOp := func() { step(m, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}) }
	check := func(want ...string) {
		t.Helper()
		g, _ := m.tableview.Record()
		if g.Data == nil {
			t.Fatal(ansi.Strip(m.View().Content))
		}
		var got []string
		for _, row := range g.Data.Rows {
			got = append(got, row[0])
		}
		if !slices.Equal(got, want) {
			t.Fatalf("orders %v, want %v\n%s", got, want, ansi.Strip(m.View().Content))
		}
	}
	press('f')
	prevOp()
	typeText(m, "102")
	press(tea.KeyEnter)
	if m.filter == nil || !strings.Contains(ansi.Strip(m.shortHelp()), "low,high") {
		t.Fatal("incomplete interval accepted or no correction suggested")
	}
	typeText(m, ",106")
	press(tea.KeyEnter)
	check("102", "103", "104", "105", "106")

	typeText(m, "lllf")
	prevOp()
	prevOp()
	typeText(m, "paid, shipped")
	press(tea.KeyEnter)
	check("102", "103", "104", "106")
	press('s')
	before := m.tableview.Bookmark()
	press('F')
	if m.picker == nil || !strings.Contains(ansi.Strip(m.View().Content), "Remove a filter") {
		t.Fatal("missing filter picker")
	}
	typeText(m, "between")
	press(tea.KeyEnter)
	check("101", "102", "104", "106", "103", "107")
	after := m.tableview.Bookmark()
	if len(before.Query.Filters) != 2 || before.Query.Filters[0].Op != db.OpBetween ||
		len(after.Query.Filters) != 1 || !reflect.DeepEqual(after.Query.Filters[0], before.Query.Filters[1]) ||
		after.Query.Sort != "status" || after.Page != 0 || after.Column != 3 || m.picker != nil {
		t.Fatalf("filter removal affected unrelated state, before %+v after %+v", before, after)
	}
	press('F')
	press(tea.KeyEscape)
	if !reflect.DeepEqual(after, m.tableview.Bookmark()) {
		t.Fatal("cancelling filter removal changed the query")
	}
	press('F')
	press(tea.KeyEnter)
	check("101", "102", "104", "106", "105", "103", "107")
}

func TestFilterOperatorCycleAndCSV(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, "lllf")
	for i, op := range filterOperators {
		if m.filter == nil || m.filter.index != i {
			t.Fatal("lost filter focus")
		}
		for _, width := range []int{32, 45, 64, 80, 120} {
			step(m, tea.WindowSizeMsg{Width: width, Height: 14})
			help := m.shortHelp()
			if ansi.StringWidth(help) > width || !strings.Contains(ansi.Strip(help), db.Filter{Op: op.op}.Operator()) {
				t.Fatalf("operator %s at %d columns: %s", op.op, width, help)
			}
		}
		step(m, tea.KeyPressMsg{Code: tea.KeyTab})
	}
	if m.filter.index != 0 {
		t.Fatal("last operator should wrap to equality")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	step(m, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	typeText(m, `"unclosed`)
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	if m.filter == nil || m.filter.problem == "" {
		t.Fatal("invalid CSV accepted")
	}
	m.filter.input.SetValue(`"", "NULL", "a,b","a""b", "  雪  "`)
	got, err := m.filter.criterion()
	if err != nil || !slices.Equal(got.Values, []string{"", "NULL", "a,b", `a"b`, "  雪  "}) {
		t.Fatalf("unexpected filter %+v, %v", got, err)
	}
	dispatch(step(m, controlKey('n')))
	if filters := m.tableview.Bookmark().Query.Filters; len(filters) != 1 || !filters[0].Null || filters[0].Value != "" || filters[0].Values != nil {
		t.Fatalf("NULL kept typed values: %+v", filters)
	}
}

func TestFilterSameColumn(t *testing.T) {
	m, dispatch := demoApp(t)
	add := func(op db.FilterOp, value string) {
		dispatch(m.addFilter(db.Filter{Column: "id", Op: op, Value: value}))
	}
	add(db.OpAtLeast, "102")
	add(db.OpLess, "106")
	previous := m.tableview.Bookmark()
	add(db.OpAtLeast, "103")
	g, _ := m.tableview.Record()
	if len(g.Data.Rows) != 3 || g.Data.Rows[0][0] != "103" || g.Data.Rows[2][0] != "105" || previous.Query.Filters[0].Value != "102" {
		t.Fatalf("combined operators or bookmark changed: %+v", g.Data)
	}
}
