package queryeditor

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/grid"
)

type ExecuteQueryMsg struct {
	Query string
	token *string
}
type QueryResultMsg struct {
	Result *db.QueryResult
	Query  string
}
type QueryErrMsg struct {
	Err   error
	Query string
}

// Keep only the most recent layout per editor. The Bubble Tea update/view
// loop owns it. Changing the visible height only changes the slice we show.
type listingKey struct {
	source              string
	width, line, column int
	passive             bool
	selection           render.SQLSelection
	marker              render.SQLMarker
	cursors             *cursorSet
	theme               uint64
}

type listing struct {
	key   listingKey
	lines []string
	caret int
}

// Keep the original grid, including its selection, measured widths and open
// record. Switching results never copies rows or rebuilds a grid.
type resultSet struct {
	results grid.Model
	query   string
	bytes   int64
}

// Model uses the textarea for editing and renders SQL independently. Highlight
// escape sequences never enter the SQL sent to the server or its history.
type Model struct {
	listing                    *listing
	menu                       *completionMenu
	scopes                     *selectionPath
	undo                       *draftEdit
	cursors                    *cursorSet
	textarea                   textarea.Model
	focused, loading, browsing bool
	focusMode                  bool
	pending                    *string
	origin                     *queryOrigin
	marker                     render.SQLMarker
	partial                    bool
	width, height              int
	beside                     bool
	editorPercent              int
	*resultSet
	recent     []*resultSet
	err        string
	notice     string
	history    []string
	historyIdx int
	draft      string
	target     string
	pane       string
}

func New() Model {
	ta := textarea.New()
	ta.SetVirtualCursor(false)
	ta.Prompt = ""
	ta.MaxHeight = 0
	ta.MaxWidth = 0
	return Model{listing: &listing{}, resultSet: &resultSet{}, textarea: ta, historyIdx: -1}
}

func (m Model) editorHeight() int {
	if m.sideBySide() {
		return max(1, m.height-1)
	}
	available := max(1, m.height-2)
	if !m.focusMode && m.editorPercent != 0 && available >= 5 {
		return min(available-3, max(2, available*m.editorPercent/100))
	}
	if m.menu != nil {
		return max(1, min(14, available/2))
	}
	if m.focusMode && m.browsing {
		return 0 // Keep the buffer and result headers above the grid.
	}
	if m.editorOnly() {
		return available
	}
	if m.browsing {
		return min(4, max(1, available*2/5))
	}
	if m.results.Data == nil && m.err == "" && !m.loading {
		return max(1, available-2)
	}
	if m.marker.Line > 0 && available >= 4 {
		// Leave room below a centered cursor for the annotation.
		return min(14, max(3, available*2/5))
	}
	return min(14, max(1, available*2/5))
}

func (m *Model) SetSize(w, h int) {
	m.SetPaneSize(w, h, "")
}

// SetPaneSize uses an empty side for the regular, single-buffer layout.
func (m *Model) SetPaneSize(w, h int, side string) {
	m.pane = side
	m.width, m.height = w, h
	m.textarea.SetWidth(max(8, m.editorWidth()-1))
	m.textarea.SetHeight(max(1, m.editorHeight()))
}

func (m *Model) SetFocused(focused bool) {
	m.focused = focused
	if focused {
		m.textarea.Focus()
	} else {
		m.focusMode = false
		m.DismissCompletion()
		m.textarea.Blur()
	}
}

func (m *Model) SetTarget(target string) {
	m.ClearResults()
	m.scopes = nil
	m.target = render.Cell(target)
}

func (m Model) SQL() string { return m.textarea.Value() }

func (m Model) HasSelection() bool { return m.textarea.HasSelection() }

// Results is the stable export source. Browsing can also use partial rows.
func (m Model) Results() *db.QueryResult {
	if m.loading {
		return nil
	}
	return m.results.Data
}

func (m Model) visibleResults() *db.QueryResult {
	if m.loading && !m.partial {
		return nil
	}
	return m.results.Data
}

func (m *Model) edit() {
	m.browsing = false
	m.results.ReleaseViewport()
}

func (m *Model) CancelRun() { m.loading, m.pending, m.origin = false, nil, nil }

func (m Model) Running() bool { return m.loading }

// A queued F5 or F6 may arrive after cancellation, a new run, or a new
// connection. Consume its token once, before even asking for approval.
func (m *Model) TakeRun(msg ExecuteQueryMsg) bool {
	if !m.loading || m.pending == nil || msg.token != m.pending {
		return false
	}
	m.pending = nil
	return true
}

// BeginRead reserves the results pane for a confirmed read without changing
// the editor draft, its selection or its history.
func (m *Model) BeginRead() bool {
	if m.loading {
		return false
	}
	m.DismissCompletion()
	m.edit()
	m.notice = ""
	m.clearDiagnostic()
	m.loading = true
	m.pending = nil // Invalidate queued submissions from before this read.
	return true
}

func (m *Model) SetQuery(sql string) {
	m.resetDraft()
	m.textarea.SetValue(sql)
}

func (m *Model) resetDraft() {
	m.clearDiagnostic()
	m.DismissCompletion()
	m.scopes = nil
	m.undo, m.cursors = nil, nil
	m.notice = ""
	m.edit()
	m.historyIdx, m.draft = -1, ""
}

// ReplaceDraft refuses a partial or sanitized external edit. Check a fresh
// buffer before dismissing completion or clearing the original selection.
func (m *Model) ReplaceDraft(sql string) bool {
	if !m.setExactText(sql, len(sql)) {
		return false
	}
	m.resetDraft()
	return true
}

func (m *Model) setExactText(sql string, caret int) bool {
	next := m.textarea
	// Prepending the prefix places the caret directly, avoiding a walk
	// through thousands of visual rows on every simultaneous keystroke.
	if caret == len(sql) {
		next.SetValue(sql)
	} else {
		next.SetValue(sql[caret:])
		next.MoveToBegin()
		next.InsertString(sql[:caret])
	}
	if next.Value() != sql {
		return false
	}
	m.clearDiagnostic()
	m.textarea = next
	m.scopes = nil
	return true
}

// InsertSQL keeps the draft on both sides of the caret, even when the
// snippet was selected from the palette while browsing query results.
func (m *Model) InsertSQL(sql string) {
	if m.cursors != nil {
		m.edit()
		m.editCursors(sql, 0)
		return
	}
	m.resetDraft()
	m.textarea.ClearSelection()
	m.textarea.InsertString(sql)
}

// ResultColumns includes the selected result's F7 layout even when focus
// has returned to the draft.
func (m Model) ResultColumns() []render.Column { return m.results.ColumnOrder() }

func (m *Model) ColumnGrid() *grid.Model {
	if !m.browsing || m.visibleResults() == nil || len(m.results.Data.Columns) == 0 {
		return nil
	}
	return &m.results
}

func (m Model) Browsing() bool        { return m.browsing }
func (m Model) FocusMode() bool       { return m.focusMode }
func (m *Model) SetFocusMode(on bool) { m.focusMode = on }

func (m *Model) Run() tea.Cmd {
	m.DismissCompletion()
	sql := m.SQL()
	return m.run(sql, sqlRange{0, len(sql)}.trim(sql))
}

func (m *Model) run(draft string, span sqlRange) tea.Cmd {
	m.notice = ""
	if m.cursors != nil {
		m.notice = "Press Esc to return to one cursor before running SQL."
		return nil
	}
	if span.lo == span.hi || m.loading {
		return nil
	}
	m.clearDiagnostic()
	// A statement can be a small substring of a much larger draft.
	query := strings.Clone(draft[span.lo:span.hi])
	m.loading = true
	if len(m.history) == 0 || m.history[len(m.history)-1] != query {
		m.history = append(m.history, query)
	}
	m.historyIdx, m.draft = -1, ""
	// The address identifies this exact submission across all editors.
	m.origin = &queryOrigin{draft, span, m.textarea.Line(), m.textarea.Column()}
	m.pending = &query
	msg := ExecuteQueryMsg{Query: query, token: m.pending}
	return func() tea.Msg { return msg }
}

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	if m.browsing && m.results.FieldInput(msg) {
		return m, nil
	}
	switch msg := msg.(type) {
	case CompletionMsg:
		if m.menu != nil && msg.Owner == m.menu.owner && msg.Owner.Err() == nil {
			m.menu.matches, m.menu.pending = msg.Matches, false
		}
		return m, nil
	case tea.PasteMsg:
		m.notice = ""
		m.DismissCompletion()
		if m.cursors != nil && m.focused && !m.browsing {
			m.editCursors(msg.Content, 0)
			return m, nil
		}
	case cursorPaste:
		if m.cursors != nil && m.cursors == msg.owner && m.focused && !m.browsing {
			if msg.err != nil {
				m.notice = "Clipboard unavailable."
			} else {
				m.editCursors(msg.text, 0)
			}
		}
		return m, nil
	case QueryResultMsg:
		m.AddBatch(msg.Query, render.NewGrid(msg.Result), false)
		return m, nil
	case QueryErrMsg:
		m.marker = render.SQLMarker{}
		m.err = m.queryError(msg)
		m.CancelRun()
		m.browsing, m.partial = false, false
		m.resultSet = &resultSet{}
		return m, nil
	case tea.KeyPressMsg:
		m.notice = ""
		m.marker.Reveal = false
		key := msg.String()
		if m.menu != nil && m.completionKey(key) {
			return m, nil
		}
		if key == "ctrl+o" && m.visibleResults() != nil && len(m.results.Data.Columns) > 0 {
			if m.browsing {
				m.edit()
			} else {
				m.browsing = true
			}
			if m.focusMode {
				m.textarea.SetHeight(max(1, m.editorHeight()))
			}
			return m, nil
		}
		if m.browsing {
			if key == "esc" {
				m.edit()
				return m, nil
			}
			area := m.resultArea()
			cmd := m.results.Key(key, area.width, area.height)
			return m, cmd
		}
		switch key {
		case "alt+e":
			m.JumpToError()
			return m, nil
		case "alt+n":
			m.SelectNextOccurrence()
			return m, nil
		case "ctrl+enter", "f5":
			cmd := m.Run()
			return m, cmd
		case "ctrl+z":
			m.undoEdit()
			return m, nil
		case "ctrl+r":
			m.clearDiagnostic()
			m.scopes = nil
			m.undo, m.cursors = nil, nil
			m.textarea.Reset()
			m.historyIdx, m.draft = -1, ""
			return m, nil
		case "ctrl+p":
			if len(m.history) == 0 {
				return m, nil
			}
			m.clearDiagnostic()
			m.scopes = nil
			m.undo, m.cursors = nil, nil
			if m.historyIdx == -1 {
				m.draft = m.textarea.Value()
				m.historyIdx = len(m.history) - 1
			} else if m.historyIdx > 0 {
				m.historyIdx--
			}
			m.textarea.SetValue(m.history[m.historyIdx])
			return m, nil
		case "ctrl+n":
			if m.historyIdx == -1 {
				return m, nil
			}
			m.clearDiagnostic()
			m.scopes = nil
			m.undo, m.cursors = nil, nil
			if m.historyIdx < len(m.history)-1 {
				m.historyIdx++
				m.textarea.SetValue(m.history[m.historyIdx])
			} else {
				m.historyIdx = -1
				m.textarea.SetValue(m.draft)
			}
			return m, nil
		}
		if m.cursors != nil && m.focused {
			cmd := m.cursorInput(msg)
			return m, cmd
		}
	}
	if m.browsing || m.cursors != nil {
		return m, nil
	}
	// Invalidate the submission on the first change, even if the draft
	// later returns to identical text before the driver replies.
	watch := m.origin != nil || m.err != ""
	var before string
	if watch {
		before = m.SQL()
	}
	var cmd tea.Cmd
	m.textarea, cmd = m.textarea.Update(msg)
	if watch && m.SQL() != before {
		m.clearDiagnostic()
	}
	if _, key := msg.(tea.KeyPressMsg); key || !m.textarea.HasSelection() {
		m.scopes = nil
	}
	if m.undo != nil && m.SQL() != m.undo.after {
		m.undo = nil
	}
	return m, cmd
}

func (m Model) cursorLine() int {
	if m.pane == "" && (!m.focused || m.browsing) {
		return -1
	}
	return m.textarea.Line()
}

// sqlWindow returns the lines on screen and their offset in the wrapped SQL.
func (m Model) sqlWindow() ([]string, int) {
	h := m.editorHeight()
	key := listingKey{source: m.SQL(), width: max(1, m.editorWidth()-1), line: m.cursorLine(), column: m.textarea.Column(), theme: theme.Revision()}
	key.marker = m.marker
	key.passive = m.pane != "" && (!m.focused || m.browsing)
	if m.cursors != nil && key.line >= 0 {
		key.cursors = m.cursors
		key.line, key.column = lineColumn(key.source[:m.cursors.latest().Start])
	} else if start, end, ok := m.textarea.Selection(); ok && key.line >= 0 && !key.passive {
		key.selection = render.SQLSelection{StartLine: start.Row, StartCol: start.Col, EndLine: end.Row, EndCol: end.Col}
	}
	cache := m.listing
	if cache.lines == nil || cache.key != key {
		cache.key = key
		cache.lines, cache.caret = key.cursor().Draw(key.source, key.width, key.selection)
		if key.source == "" {
			cache.lines[0] += components.Muted("SELECT …")
		}
	}
	lines, caret := cache.lines, cache.caret
	start := max(0, min(caret-h/2, len(lines)-h))
	return lines[start:min(start+h, len(lines))], start
}

// Click takes coordinates relative to the SQL header. Hit-test against
// the original view before changing modes, since that resizes both panes.
func (m *Model) Click(x, y int) bool {
	if x < 0 || x >= m.width-1 || y < 1 || y >= m.height {
		return false
	}
	m.notice = ""
	area := m.resultArea()
	if x >= area.x && y >= area.y && x < area.x+area.width {
		if m.menu != nil {
			if i := m.firstSuggestion() + y - area.y; i < len(m.menu.matches.Items) {
				m.menu.index = i
				m.accept()
			}
		} else if m.gridVisible() && m.results.Click(x-area.x, y-area.y, area.width, area.height) {
			m.browsing = true
			return true
		}
		return false
	}
	if x < m.editorWidth()-1 && y <= m.editorHeight() {
		m.clickSQL(x, y-1)
		m.DismissCompletion()
		m.edit()
	}
	return false
}

func (m Model) SelectedResult() (*db.QueryResult, int) {
	row, _ := m.results.Cursor()
	return m.visibleResults(), row
}

func (m Model) SelectedCell() (*db.QueryResult, int, int) {
	row, col := m.results.Cursor()
	return m.visibleResults(), row, col
}

func (key listingKey) cursor() render.SQLCursor {
	return render.SQLCursor{Line: key.line, Col: key.column, Hidden: key.passive, Ranges: key.ranges(), Marker: key.marker}
}

func (m *Model) clickSQL(x, y int) {
	lines, start := m.sqlWindow()
	m.scopes = nil
	key := m.listing.key
	m.marker.Reveal = false
	m.ClearCursors()
	m.textarea.ClearSelection()
	if y >= len(lines) {
		m.textarea.MoveToEnd()
		return
	}
	line, col := key.cursor().Position(key.source, key.width, x, start+y)
	m.setCursor(line, col)
}

func (m *Model) setCursor(line, col int) {
	if line < m.textarea.Line()-line {
		// For clicks near the top, start at the first logical line.
		m.textarea.MoveToBegin()
	}
	// Bubbles moves one visual row at a time. Start each step at
	// the edge of the logical line to skip its soft wraps.
	for range m.textarea.Line() - line {
		m.textarea.CursorStart()
		m.textarea.CursorUp()
	}
	for range line - m.textarea.Line() {
		m.textarea.CursorEnd()
		m.textarea.CursorDown()
	}
	m.textarea.SetCursorColumn(col)
}

func (m Model) gridVisible() bool {
	return (!m.focusMode || m.browsing) && m.menu == nil && m.visibleResults() != nil
}

// RecordWheel hit-tests the visible results before resizing the editor.
func (m *Model) RecordWheel(button tea.MouseButton, x, y int) bool {
	if !m.gridVisible() || !m.results.Detail() {
		return false
	}
	area := m.resultArea()
	if x >= area.x && x < area.x+area.width && y >= area.y && y < m.height {
		m.notice = ""
		m.browsing = true
		m.results.Wheel(button, x-area.x, y-area.y, area.width, area.height)
	}
	return true
}

// Scroll moves the result selection or record viewport without editing SQL.
func (m *Model) Scroll(delta int) {
	if m.menu != nil {
		m.moveSuggestion(delta)
		return
	}
	if delta == 0 || !m.gridVisible() || len(m.results.Data.Rows) == 0 {
		return
	}
	m.notice = ""
	m.browsing = true
	key := "down"
	if delta < 0 {
		key, delta = "up", -delta
	}
	area := m.resultArea()
	for range delta {
		m.results.Key(key, area.width, area.height)
	}
}

func (m Model) View() string { return m.ViewWithHint("") }

func (m Model) ViewWithHint(resultHint string) string {
	return m.ViewBuffer("", resultHint, "◌")
}

func (m Model) ViewBuffer(name, resultHint, progress string) string {
	w, h := max(1, m.editorWidth()-1), m.editorHeight()
	t := theme.Active
	title := func(label string, active bool) string {
		if m.focused && active {
			return components.Title(theme.Symbol("› ", "> ") + label)
		}
		return lipgloss.NewStyle().Bold(theme.Bold).Render(label)
	}
	label := "SQL"
	if m.pane != "" {
		label += " " + m.pane
	}
	left, right := title(label, !m.browsing), m.target
	if m.cursors != nil {
		left += components.Title(fmt.Sprintf("  %d cursors", len(m.cursors.ranges)))
	}
	if name != "" {
		// Reserve room for the target before adding the filename. On a
		// narrow screen a selection still needs its complete F6 hint.
		room := max(4, min((w-5)/2, w-ansi.StringWidth(left)-16))
		if m.focused && !m.browsing && m.textarea.HasSelection() {
			room = min(room, max(4, w-ansi.StringWidth(left)-17))
		}
		if m.pane != "" {
			room = max(room, 8) // Keep "*Draft 1" visible at the minimum split width.
		}
		left += " " + ansi.Truncate(name, room, "…")
		right = ansi.Truncate(right, max(1, w-3-ansi.StringWidth(left)), "…")
	}
	if m.focused && !m.browsing && m.cursors == nil && !m.focusMode {
		pos := fmt.Sprintf("Ln %d  Col %d", m.textarea.Line()+1, m.textarea.Column()+1)
		if m.textarea.HasSelection() {
			left += components.Muted("  F6 selection")
		}
		available := max(1, w-4-ansi.StringWidth(left))
		right = components.Across(available, right, pos)
	}
	header := components.Bar(m.editorWidth(), left, components.Muted(ansi.Truncate(right, max(1, w-6), "…")))
	if h > 0 {
		lines, _ := m.sqlWindow()
		header += "\n" + components.Surface(m.editorWidth(), h, t.Bg, strings.Join(lines, "\n"))
	}
	if m.editorOnly() {
		return header + "\n" + m.focusStatus(progress)
	}
	area := m.resultArea()
	w = max(1, area.width)
	label = title("Results", m.browsing)
	var body, hint string
	switch {
	case m.menu != nil:
		label, hint, body = m.suggestionView()
	case m.loading && !m.partial:
		body = theme.Symbol(progress+" Executing query…", "~ Executing query...")
		if resultHint != "" {
			body = components.Muted(resultHint)
		}
	case m.notice != "":
		label = lipgloss.NewStyle().Foreground(t.Warning).Render("Warning")
		body = lipgloss.NewStyle().Foreground(t.Warning).Render(ansi.Hardwrap(m.notice, w, true))
	case m.err != "":
		if m.CanJumpToError() {
			hint = "alt+e jump"
		}
		if len(m.recent) > 0 && (hint == "" || w >= 38) {
			hint = strings.TrimSpace(hint + "  F8 last result")
		}
		body = lipgloss.NewStyle().Foreground(t.Error).Render(ansi.Hardwrap(m.err, w, true))
	case m.results.Data != nil:
		result := m.results.Data
		if m.partial {
			label += " " + theme.Symbol(progress, "~") + components.Muted(" partial  "+result.Summary())
		}
		if resultHint != "" {
			hint = resultHint
		} else if m.browsing {
			hint = m.results.Position()
		} else if len(result.Columns) > 0 {
			hint = "ctrl+o browse"
		}
		if !m.partial {
			label = m.resultLabel(label, hint)
		}
		if m.browsing && m.focused {
			body = m.results.View(w, max(1, area.height))
		} else {
			body = m.results.UnfocusedView(w, max(1, area.height))
		}
	case m.cursors != nil:
		body = components.Muted("  esc clear  ·  ctrl+z undo")
		if m.cursors.selecting() {
			body = components.Muted("  esc clear  ·  alt+n next")
		}
	default:
		message := "  F5 or ctrl+enter to run all  ·  F6 selection or statement"
		if w < ansi.StringWidth(message) {
			message = "  F5 all  ·  F6 statement"
			if m.textarea.HasSelection() {
				message = "  F5 all  ·  F6 selection"
			}
		}
		body = components.Muted(message)
	}
	if m.focusMode && !m.browsing {
		// Completion and warnings temporarily replace the status line.
		switch {
		case m.partial:
			label += " · partial"
		case m.loading:
			label += " · running"
		case m.results.Data != nil && m.results.Data.Truncated:
			label += " · truncated"
		}
	}
	heading := components.Bar(w+1, label, components.Muted(hint))
	if m.sideBySide() {
		divider := components.Muted(strings.Repeat(theme.Symbol("│", "|")+"\n", m.height-1) + theme.Symbol("│", "|"))
		return lipgloss.JoinHorizontal(lipgloss.Top, header, divider,
			heading+"\n"+components.Surface(w+1, area.height, t.Bg, body))
	}
	if area.height <= 0 {
		return components.Surface(m.width, m.height, t.Bg, strings.Join([]string{header, heading}, "\n"))
	}
	return strings.Join([]string{header, heading, components.Surface(m.width, area.height, t.Bg, body)}, "\n")
}

func (m Model) editorOnly() bool {
	return m.focusMode && !m.browsing && m.menu == nil && m.notice == "" && (m.err == "" || m.loading)
}

// In editor-only mode, keep the status of the hidden grid visible without
// formatting its cells. A selection still determines the scope of F6.
func (m Model) focusStatus(progress string) string {
	left := ""
	right := fmt.Sprintf("Ln %d  Col %d", m.textarea.Line()+1, m.textarea.Column()+1)
	switch {
	case m.partial:
		left = theme.Symbol(progress, "~") + " partial  " + m.results.Data.Summary()
	case m.loading:
		left = theme.Symbol(progress, "~") + " Executing query"
	case m.results.Data != nil:
		left = render.Cell(m.results.Data.Summary())
	}
	if m.textarea.HasSelection() {
		right = "F6 selection"
		if !m.loading && m.results.Data != nil && m.results.Data.Truncated && ansi.StringWidth(left+right)+4 > m.width {
			left = fmt.Sprintf("%d · truncated", len(m.results.Data.Rows))
		}
	}
	return components.Bar(m.width, left, components.Muted(right))
}
