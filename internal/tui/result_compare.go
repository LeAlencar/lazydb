package tui

import (
	"fmt"
	"slices"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/rowdata"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
)

type comparisonStep int

const (
	pickBefore comparisonStep = iota
	pickAfter
	pickKeys
	viewChanges
	viewSQLDiff
)

// The comparison owns its cursors. In particular, choosing a result doesn't
// move the editor through history or touch a grid's projection or record.
type resultComparison struct {
	drafts        *draftComparison
	results       []queryeditor.QueryResultMsg
	step          comparisonStep
	before, after int
	cursor        int
	keys          []bool
	warning       string

	diff       *rowdata.Diff
	rows       []comparisonRow
	row, field int
}

type comparisonRow struct {
	kind           string
	rowdata.Change // a nil row means that side is absent, a nil cell is SQL NULL
}

func (m *Model) openComparison() {
	results := m.queryeditor.ComparisonResults()
	if results == nil {
		if m.cancelQuery == nil && !m.queryeditor.Completing() {
			m.statusbar.SetStatus("Need two retained SQL results in this tab")
		}
		return
	}
	m.drag = noDivider
	m.comparison = &resultComparison{results: results, cursor: len(results) - 2, after: len(results) - 1}
}

func (w *workspace) closeComparison() {
	if w.comparison != nil {
		if d := w.comparison.drafts; d != nil && d.cancel != nil {
			d.cancel()
		}
		w.comparison = nil
		w.dialog = nil // expanded values or SQL from this comparison
	}
}

func (m *Model) comparisonKey(key string) tea.Cmd {
	p := m.comparison
	if p.drafts != nil {
		if cmd, handled := m.draftComparisonKey(key); handled {
			return cmd
		}
	}
	if p.drafts == nil && key == "d" && (p.step == pickBefore || p.step == pickAfter) {
		m.openDraftComparison()
		return nil
	}
	switch key {
	case "ctrl+c":
		return tea.Quit
	case "q", "esc", "f11", "ctrl+k":
		m.closeComparison()
		return nil
	case "backspace":
		p.warning = ""
		switch p.step {
		case pickBefore:
			m.closeComparison()
		case pickAfter:
			p.step, p.cursor = pickBefore, p.before
		case pickKeys:
			p.step, p.cursor = pickAfter, p.after
		case viewChanges:
			p.step, p.diff, p.rows = pickKeys, nil, nil
		}
		return nil
	}
	if p.step == viewChanges {
		m.changeKey(key)
		return nil
	}
	switch key {
	case "up", "k":
		p.cursor--
	case "down", "j":
		p.cursor++
	case "pgup":
		p.cursor -= p.pageSize(m.height - 1)
	case "pgdown":
		p.cursor += p.pageSize(m.height - 1)
	case "home", "g":
		p.cursor = 0
	case "end", "G":
		p.cursor = p.count() - 1
	case "v", "V":
		if p.step != pickKeys {
			r := p.results[p.cursor]
			title := fmt.Sprintf("SQL #%d", p.cursor+1)
			if r.Result.Truncated {
				title += " · truncated"
			}
			m.dialog = &dialog{title: title, lines: m.sqlPreviewLines(r.Query)}
		}
	case "space":
		if p.step == pickKeys {
			p.keys[p.cursor] = !p.keys[p.cursor]
		}
	case "enter":
		switch p.step {
		case pickBefore:
			p.before = p.cursor
			if p.after == p.before {
				p.after = (p.before + 1) % len(p.results)
			}
			p.step, p.cursor = pickAfter, p.after
		case pickAfter:
			if p.cursor == p.before {
				p.warning = "Choose a different result"
				return nil
			}
			p.after = p.cursor
			p.keys = make([]bool, len(p.results[p.before].Result.Columns))
			p.step, p.cursor = pickKeys, 0
		case pickKeys:
			m.compareResults()
			return nil
		}
	default:
		return nil
	}
	p.warning = ""
	p.cursor = min(max(0, p.cursor), p.count()-1)
	return nil
}

func (p *resultComparison) count() int {
	if p.step == pickKeys {
		return len(p.keys)
	}
	return len(p.results)
}

func (m *Model) compareResults() {
	p := m.comparison
	left, right := p.results[p.before].Result, p.results[p.after].Result
	var keys []string
	for i, marked := range p.keys {
		if marked {
			if left.Columns[i] == "" {
				p.warning = "Key columns need names"
				return
			}
			// Pass each name once so Compare reports ambiguous label
			// positions even when both occurrences were marked.
			if !slices.Contains(keys, left.Columns[i]) {
				keys = append(keys, left.Columns[i])
			}
		}
	}
	if len(keys) == 0 {
		p.warning = "Press space to mark a key"
		return
	}
	// Use the same exact labels, NULL-aware composite keys and uncertain
	// matches as offline diff. Both inputs already fit the history budget.
	d, err := rowdata.Compare(m.session, left, right, keys, 0)
	if err != nil {
		p.warning = err.Error()
		return
	}
	p.showDiff(d)
}

func (p *resultComparison) showDiff(d *rowdata.Diff) {
	p.diff, p.step, p.warning = d, viewChanges, ""
	p.rows = make([]comparisonRow, 0, d.TotalRows)
	for _, change := range d.Changed {
		p.rows = append(p.rows, comparisonRow{"~ Changed", change})
	}
	for _, row := range d.Removed {
		p.rows = append(p.rows, comparisonRow{"- Removed", rowdata.Change{Before: row}})
	}
	for _, row := range d.Inserted {
		p.rows = append(p.rows, comparisonRow{"+ Added", rowdata.Change{After: row}})
	}
	for _, row := range d.UnmatchedBefore {
		p.rows = append(p.rows, comparisonRow{"? Before only", rowdata.Change{Before: row}})
	}
	for _, row := range d.UnmatchedAfter {
		p.rows = append(p.rows, comparisonRow{"? After only", rowdata.Change{After: row}})
	}
	p.selectChange(0)
}

func (p *resultComparison) selectChange(i int) {
	p.row, p.field = max(0, min(i, len(p.rows)-1)), 0
	if len(p.rows) > 0 && len(p.rows[p.row].Columns) > 0 {
		p.field = p.rows[p.row].Columns[0]
	}
}

func (m *Model) changeKey(key string) {
	p := m.comparison
	width, height := m.width, m.height-1
	if p.drafts != nil {
		width, height = p.drafts.resultSize(width, height)
	}
	if len(p.rows) == 0 {
		return
	}
	switch key {
	case "left", "h":
		p.selectChange(p.row - 1)
	case "right", "l":
		p.selectChange(p.row + 1)
	case "home", "g":
		p.selectChange(0)
	case "end", "G":
		p.selectChange(len(p.rows) - 1)
	case "up", "k":
		p.field = max(0, p.field-1)
	case "down", "j":
		p.field = min(len(p.keys)-1, p.field+1)
	case "pgup":
		p.field = max(0, p.field-p.fieldPage(width, height))
	case "pgdown":
		p.field = min(len(p.keys)-1, p.field+p.fieldPage(width, height))
	case "enter":
		r := p.rows[p.row]
		title := r.kind
		if p.diff.Truncated {
			title = "Incomplete · " + title
		}
		m.dialog = &dialog{title: title, lines: []string{
			strconv.Quote(p.diff.Columns[p.field]),
			"Before  " + comparisonValue(r.Before, p.field, p.diff.BeforeTruncated, 0),
			"After   " + comparisonValue(r.After, p.field, p.diff.AfterTruncated, 0),
		}}
	}
}
