package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/history"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
)

type draftVersion struct {
	label, status string
	queryeditor.QueryResultMsg
}

type draftComparison struct {
	versions                      []draftVersion
	before, after                 int
	lines                         []draftLine
	changes                       []int
	line                          int
	focusSQL                      bool
	historyEnabled, historyLoaded bool
	cancel                        context.CancelFunc
}

func (d *draftComparison) pair() string {
	return "Before " + d.versions[d.before].label + " " + theme.Symbol("→", "->") + " After " + d.versions[d.after].label
}

func (d *draftComparison) canCompare() bool {
	return d.versions[d.before].Result != nil && d.versions[d.after].Result != nil
}

func draftResultStatus(result *db.QueryResult) string {
	if result.Truncated {
		return "truncated"
	}
	return db.RowCountLabel(len(result.Rows))
}

// Freeze the versions visible in this tab at open. Never match by text
// across buffers or substitute an older grid for the selected execution.
func (m *Model) openDraftComparison() {
	d := &draftComparison{historyEnabled: m.cfg.History}
	var runs []draftVersion
	for _, b := range m.buffers {
		editor := b.queryeditor
		version := draftVersion{label: fmt.Sprintf("B%d", b.number), status: "missing"}
		version.Query = editor.SQL()
		retained := editor.RetainedResults()
		data := editor.Results()
		selected := slices.IndexFunc(retained, func(run queryeditor.QueryResultMsg) bool { return run.Result == data })
		// F5 trims the same outer whitespace before sending the draft.
		switch {
		case editor.PartialResult():
			version.status = "partial"
		case editor.Running():
			version.status = "pending"
		case data == nil || len(data.Columns) == 0:
		case strings.TrimSpace(version.Query) != editor.ResultSQL():
			version.status = "stale"
			if data.Truncated {
				version.status = "stale, truncated"
			}
		case selected < 0:
			version.status = "live only"
			if data.Truncated {
				version.status = "live only, truncated"
			}
		default:
			version.Result, version.status = data, fmt.Sprintf("#%d %s", selected+1, draftResultStatus(data))
		}
		d.versions = append(d.versions, version)
		for i, r := range retained {
			runs = append(runs, draftVersion{fmt.Sprintf("B%d#%d", b.number, i+1), draftResultStatus(r.Result), r})
		}
	}
	d.versions = append(d.versions, runs...)
	m.comparison = &resultComparison{drafts: d}
	m.drag = noDivider
}

type draftHistoryMsg struct {
	entries []history.Entry
	err     error
}

func (m *Model) loadDraftHistory() tea.Cmd {
	p := m.comparison
	d := p.drafts
	if !m.cfg.History || !d.historyEnabled {
		p.warning = "Saved SQL history is off"
		return nil
	}
	if d.cancel != nil || d.historyLoaded {
		return nil
	}
	ctx, cancel := context.WithCancel(m.session)
	d.cancel = cancel
	store := m.queries
	return bind(m.workspace, request(ctx, 5*time.Second, func(ctx context.Context) tea.Msg {
		entries, err := store.Recent(ctx)
		return draftHistoryMsg{entries, err}
	}))
}

func (m *Model) receiveDraftHistory(msg draftHistoryMsg) {
	p := m.comparison
	if p == nil || p.drafts == nil || p.drafts.cancel == nil {
		return
	}
	d := p.drafts
	d.cancel()
	d.cancel = nil
	if msg.err != nil || !m.cfg.History {
		p.warning = "SQL history unavailable"
		return
	}
	if len(msg.entries) == 0 {
		p.warning = "No saved SQL"
		return
	}
	// The store only identifies statements. A repeated string cannot
	// identify the execution that produced a particular result.
	for i, e := range msg.entries {
		d.versions = append(d.versions, draftVersion{label: fmt.Sprintf("H%d", i+1), status: "missing", QueryResultMsg: queryeditor.QueryResultMsg{Query: e.Query}})
	}
	d.historyLoaded = true
	p.cursor = len(d.versions) - len(msg.entries)
}

func (d *draftComparison) selectPair(p *resultComparison) {
	d.after = p.cursor
	left, right := d.versions[d.before], d.versions[d.after]
	d.lines = compareDraftLines(left.Query, right.Query)
	d.line, d.changes = 0, nil
	for i, l := range d.lines {
		if l.changed() {
			d.changes = append(d.changes, i)
		}
	}
	if len(d.changes) != 0 {
		d.line = d.changes[0]
	}
	p.step = viewSQLDiff
	if d.canCompare() {
		p.before, p.after = 0, 1
		p.results = []queryeditor.QueryResultMsg{left.QueryResultMsg, right.QueryResultMsg}
		p.keys = make([]bool, len(left.Result.Columns))
	}
}

func (m *Model) draftComparisonKey(key string) (tea.Cmd, bool) {
	p := m.comparison
	d := p.drafts
	switch key {
	case "ctrl+c", "q", "esc", "f11", "ctrl+k":
		return nil, false
	case "backspace":
		p.warning = ""
		switch p.step {
		case pickAfter:
			p.step, p.cursor = pickBefore, d.before
		case viewSQLDiff:
			p.step, p.cursor = pickAfter, d.after
			d.lines, d.changes, p.results, p.keys = nil, nil, nil, nil
		case pickKeys:
			p.step = viewSQLDiff
		default:
			d.focusSQL = false
			return nil, false
		}
		return nil, true
	}
	if p.step == pickKeys {
		return nil, false
	}
	if p.step == pickBefore || p.step == pickAfter {
		if d.cancel != nil {
			return nil, true
		}
		p.warning = ""
		switch key {
		case "H", "h":
			return m.loadDraftHistory(), true
		case "v", "V":
			v := d.versions[p.cursor]
			m.dialog = &dialog{title: v.label + " · " + v.status, lines: m.sqlPreviewLines(v.Query)}
		case "enter":
			if p.step == pickBefore {
				d.before = p.cursor
				p.cursor = (p.cursor + 1) % len(d.versions)
				p.step = pickAfter
			} else if p.cursor == d.before {
				p.warning = "Choose a different version"
			} else {
				d.selectPair(p)
			}
		default:
			p.cursor = planMove(key, p.cursor, max(1, m.height-7), len(d.versions)-1)
		}
		return nil, true
	}
	if p.step == viewChanges && key == "tab" {
		d.focusSQL = !d.focusSQL
		return nil, true
	}
	switch key {
	case "n", "p":
		d.jump(key == "n")
	case "r":
		if p.step == viewSQLDiff && d.canCompare() {
			p.step, p.cursor = pickKeys, 0
		}
	default:
		if p.step == viewChanges && !d.focusSQL {
			return nil, false
		}
		if key == "enter" {
			l := d.lines[d.line]
			m.dialog = &dialog{title: l.label(), lines: []string{render.Cell(l.text)}}
		} else {
			page := m.height - 6
			if p.step == viewChanges {
				page = d.sqlHeight(m.width, m.height-1) - 2
			}
			d.line = planMove(key, d.line, max(1, page), len(d.lines)-1)
		}
	}
	return nil, true
}

func (d *draftComparison) jump(next bool) {
	if len(d.changes) == 0 {
		return
	}
	i, found := slices.BinarySearch(d.changes, d.line)
	if !next {
		i--
	} else if found {
		i++
	}
	d.line = d.changes[(i+len(d.changes))%len(d.changes)]
}
