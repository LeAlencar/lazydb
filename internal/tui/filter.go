package tui

import (
	"encoding/csv"
	"errors"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

func (m *Model) addFilter(f db.Filter) tea.Cmd {
	q := m.tableview.Bookmark().Query
	// Keep bookmarks and in-flight requests immutable. Different operators
	// can constrain the same column, e.g. >= start AND < end.
	q.Filters = slices.DeleteFunc(slices.Clone(q.Filters), func(old db.Filter) bool {
		return old.Column == f.Column && (old.Op == f.Op || old.Null || f.Null)
	})
	q.Filters = append(q.Filters, f)
	return m.applyQuery(q)
}

func (m *Model) manageFilters() tea.Cmd {
	filters := m.tableview.Bookmark().Query.Filters
	if len(filters) == 0 {
		m.statusbar.SetStatus("No filters to remove")
		return nil
	}
	m.picker = &switcher{title: "Remove a filter"}
	for i, f := range filters {
		label := tableview.FilterLabel(f)
		m.picker.source = append(m.picker.source, paletteEntry{title: label, action: "drop-filter", tab: i})
		m.picker.labels = append(m.picker.labels, label)
	}
	return nil
}

func (m *Model) removeFilter(i int) tea.Cmd {
	q := m.tableview.Bookmark().Query
	if i < 0 || i >= len(q.Filters) {
		return nil
	}
	q.Filters = slices.Delete(slices.Clone(q.Filters), i, i+1)
	return m.applyQuery(q)
}

func (m *Model) filterSelected() tea.Cmd {
	name, ok := m.tableview.Column()
	g, _ := m.tableview.Record()
	if !ok || g.Data == nil || len(g.Data.Rows) == 0 {
		return nil
	}
	row, col := g.Cursor()
	if g.Data.IsBinary(row, col) {
		m.statusbar.SetStatus("Cannot match binary data as text")
		return nil
	}
	return m.addFilter(db.Filter{Column: name, Value: g.Data.Rows[row][col], Null: g.Data.IsNull(row, col)})
}

type filterOperator struct {
	op          db.FilterOp
	placeholder string
}

var filterOperators = []filterOperator{
	{db.OpEqual, "exact value"},
	{db.OpContains, "literal text"},
	{db.OpGreater, "lower bound"},
	{db.OpAtLeast, "lower bound"},
	{db.OpLess, "upper bound"},
	{db.OpAtMost, "upper bound"},
	{db.OpNotEqual, "value to exclude"},
	{db.OpNotNull, ""},
	{db.OpIn, "one,two,…"},
	{db.OpBetween, "low,high"},
}

type columnFilter struct {
	column  string
	input   textinput.Model
	index   int
	problem string
}

func (m *Model) startFilter() tea.Cmd {
	name, ok := m.tableview.Column()
	if !ok {
		return nil
	}
	m.focus(panelMain)
	m.filter = &columnFilter{column: name, input: newInput(filterOperators[0].placeholder)}
	return tea.Batch(m.filter.input.Focus(), m.transition())
}

func (f *columnFilter) criterion() (db.Filter, error) {
	criterion := db.Filter{Column: f.column, Op: filterOperators[f.index].op, UserInput: true}
	raw := f.input.Value()
	switch criterion.Op {
	case db.OpNotNull:
	case db.OpBetween, db.OpIn:
		reader := csv.NewReader(strings.NewReader(raw))
		reader.TrimLeadingSpace = true
		values, err := reader.Read()
		if err != nil || strings.ContainsAny(raw, "\r\n") {
			return db.Filter{}, errors.New("Use CSV values")
		}
		if criterion.Op == db.OpBetween && len(values) != 2 {
			return db.Filter{}, errors.New("Enter low,high")
		}
		criterion.Values = values
	default:
		criterion.Value = raw
	}
	return criterion, nil
}

func (m *Model) editFilter(msg tea.Msg) tea.Cmd {
	f := m.filter
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case "ctrl+c":
			return tea.Quit
		case "esc":
			m.filter = nil
			return nil
		case "tab", "shift+tab":
			delta := 1
			if k.String() == "shift+tab" {
				delta = -1
			}
			f.index = (f.index + delta + len(filterOperators)) % len(filterOperators)
			f.input.Placeholder = filterOperators[f.index].placeholder
			f.problem = ""
			return nil
		case "ctrl+n":
			m.filter = nil
			return m.addFilter(db.Filter{Column: f.column, Null: true, UserInput: true})
		case "enter":
			criterion, err := f.criterion()
			if err != nil {
				f.problem = err.Error()
				return nil
			}
			m.filter = nil
			return m.addFilter(criterion)
		}
	}
	if filterOperators[f.index].op == db.OpNotNull {
		return nil
	}
	if _, released := msg.(tea.KeyReleaseMsg); released {
		return nil
	}
	f.problem = ""
	_, _, space := m.filterLayout()
	f.input.SetWidth(space - 1)
	var cmd tea.Cmd
	f.input, cmd = f.input.Update(msg)
	return cmd
}

func (m Model) filterLayout() (prompt, hint string, space int) {
	f := m.filter
	op := db.Filter{Op: filterOperators[f.index].op}.Operator()
	columnWidth := max(1, min(m.width/3, 32, m.width-20-len(op)))
	prompt = " " + components.Title(ansi.Truncate(render.Cell(f.column), columnWidth, "…")+" "+op+" ")
	hint = "tab operator  enter apply  ^N NULL  esc cancel "
	if m.width-ansi.StringWidth(prompt+hint) < 17 {
		hint = "tab op  ^N NULL "
	}
	if m.width-ansi.StringWidth(prompt+hint) < 8 {
		hint = "^N NULL "
	}
	if f.problem != "" {
		hint = ansi.Truncate(f.problem, max(5, m.width-ansi.StringWidth(prompt)-8), "…") + " "
	}
	return prompt, hint, max(3, m.width-ansi.StringWidth(prompt+hint)-2)
}

func (m Model) filterFooter() string {
	prompt, hint, space := m.filterLayout()
	input := m.filter.input
	// Include the virtual cursor and recompute the visible range after a resize.
	input.SetWidth(space - 1)
	input.SetCursor(input.Position())
	if filterOperators[m.filter.index].op != db.OpNotNull {
		prompt += ansi.Truncate(input.View(), space, "…")
	}
	return components.Across(m.width, prompt, components.Muted(hint))
}
