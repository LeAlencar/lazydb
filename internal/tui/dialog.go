package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/grid"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
	"github.com/lealencar/lazydb/internal/tui/components/reportbuilder"
	"github.com/lealencar/lazydb/internal/tui/components/reporteditor"
)

type dialogMode int

const (
	messageDialog dialogMode = iota
	restoreDialog
	secretGuideDialog
	runDialog
	valueDialog
	commitDialog
	exportDialog
	planDialog
	savingDialog
	formatDialog
	reportDialog
	reportCenterDialog
	templateDialog
	templateReviewDialog
	templateHistoryDialog
	bookmarkMode
	sqlPathDialog
	sqlOverwriteDialog
	closeBufferDialog
	clearBufferDialog
	quitBuffersDialog
	paneLayoutDialog
)

type dialog struct {
	interruptSeen bool
	mode          dialogMode
	title         string
	lines         []string
	offset        int
	input         textinput.Model
	cancel        context.CancelFunc
	sql           string
	export        *exportDraft
	copyText      string
	edit          *queryeditor.FormatEdit
	profile       *columnProfile
	look          *quickLook
	data          *db.QueryResult
	row, col      int
	schema, table string
	value         *string
	session       *savedSession
	reference     *config.Connection
	report        *reportFlow
	template      *reporteditor.Model
	builder       *reportbuilder.Model
	plan          *planViewer
	bookmark      *bookmarkDialog
	file          *sqlFilePrompt
	panes         *paneManager
	versions      *templateVersions
	versionRefs   []string
	keepVersion   bool
}

type dialogResult struct {
	owner *dialog
	plan  *planViewer
	lines []string
	edit  *db.CellEdit
	rows  int
	next  tea.Cmd // next export progress update
	err   error
}

func newInput(placeholder string) textinput.Model {
	input := textinput.New()
	components.StyleFilter(&input)
	input.Prompt = ""
	input.Placeholder = placeholder
	input.SetVirtualCursor(true)
	styles := input.Styles()
	styles.Cursor.Blink = false
	input.SetStyles(styles)
	return input
}

func (m *Model) notify(title, text string) {
	m.dialog = &dialog{title: title, lines: []string{render.Cell(text)}}
}

func (m *Model) showPlan() tea.Cmd {
	sql := m.queryeditor.SQL()
	if strings.TrimSpace(sql) == "" {
		m.notify("Query plan", "Enter a SELECT statement in the SQL editor first.")
		return nil
	}
	ctx, cancel := context.WithCancel(m.session)
	d := &dialog{mode: planDialog, title: "Query plan", lines: []string{"Reading estimated plan…"}, cancel: cancel}
	m.dialog = d
	pool := m.pool
	return request(ctx, 30*time.Second, func(ctx context.Context) tea.Msg {
		viewer, err := inspectPlan(ctx, pool, sql)
		return dialogResult{owner: d, plan: viewer, err: err}
	})
}

func (m *Model) confirmSQL(sql string) {
	lines := []string{m.statusbar.Connection(), ""}
	if m.clientName != "" {
		lines = append([]string{m.clientLabel()}, lines...)
	}
	for _, line := range strings.Split(sql, "\n") {
		lines = append(lines, render.Cell(line))
	}
	m.dialog = &dialog{mode: runDialog, title: "Run SQL on production?", sql: sql, lines: lines}
}

func (m *Model) beginSQL(b *sqlBuffer) context.Context {
	b.demoResults = false
	m.tableview.ClearFilter()
	ctx, cancel := context.WithCancel(m.session)
	b.cancelQuery = cancel
	m.beginWork(sqlWork)
	if b == m.sqlBuffer {
		m.statusbar.SetRunning("running · ctrl+x cancel")
	}
	return ctx
}

func (m *Model) executeSQL(b *sqlBuffer, sql string) tea.Cmd {
	ctx := m.beginSQL(b)
	var save tea.Cmd
	if m.cfg.History && !(m.dsn == db.DemoDSN && sql == db.DemoQuery) {
		store := m.queries
		save = request(m.session, 5*time.Second, func(context.Context) tea.Msg {
			return historyResult{err: store.Add(sql)}
		})
	}
	return m.queryBatch(executeUserQueryCmd(ctx, b, sql, m.pool.ExecuteBatches), save)
}

// Keep the database read first and independently dispatchable even when
// both the optional history write and progress animation are disabled.
func (m *Model) queryBatch(read, save tea.Cmd) tea.Cmd {
	cmds := tea.BatchMsg{read}
	if progress := m.beginProgress(); progress != nil {
		cmds = append(cmds, progress)
	}
	if save != nil {
		cmds = append(cmds, save)
	}
	return func() tea.Msg { return cmds }
}

func (m *Model) startEdit() tea.Cmd {
	if m.isCockroachDB() {
		m.notify("Read-only connection", "CockroachDB connections only support reading data.")
		return nil
	}
	if m.clickHouse() {
		m.notify("Read-only table", "ClickHouse supports SELECT only.")
		return nil
	}
	g, _ := m.tableview.Record()
	if m.pool == nil || m.readOnly() || !m.tableview.DataActive() || g.Data == nil || len(g.Data.Rows) == 0 {
		m.notify("Edit cell", "Select a row on a writable table first.")
		return nil
	}
	key, ok := m.tableview.EditKey()
	if !ok {
		m.notify("Read-only cell", "Choose a non-key, non-binary cell in a table with a complete primary key.")
		return nil
	}
	r, c := g.Cursor()
	target := m.currentTable()
	old := strconv.Quote(g.Data.Rows[r][c])
	if g.Data.IsNull(r, c) {
		old = "NULL"
	}
	d := &dialog{mode: valueDialog, title: "Edit cell", schema: target.Schema, table: target.Table, data: g.Data, row: r, col: c, input: newInput("new value")}
	d.lines = []string{m.statusbar.Connection(), render.Cell(target.Schema + "." + target.Table + " · " + g.Data.Columns[c]), key, "Before  " + old}
	m.dialog = d
	return d.input.Focus()
}

func (m *Model) beginSave(d *dialog) tea.Cmd {
	pool := m.pool
	d.mode = savingDialog
	d.offset = 0
	d.lines = []string{"Saving…"}
	return request(m.session, 30*time.Second, func(ctx context.Context) tea.Msg {
		edit, err := db.EditCellReturning(ctx, pool, d.schema, d.table, d.data, d.row, d.col, d.value)
		return dialogResult{owner: d, edit: edit, err: err}
	})
}

func (m *Model) finishDialog(result dialogResult) tea.Cmd {
	d := m.dialog
	if d != result.owner || d == nil {
		return nil
	}
	if result.next != nil {
		d.lines = result.lines
		return result.next
	}
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
	if d.export != nil {
		m.finishExport(result)
		return nil
	}
	if result.err != nil {
		m.notify(d.title+" · failed", result.err.Error())
		return nil
	}
	switch {
	case d.bookmark != nil:
		m.dialog = nil
		if d.bookmark.stage == bookmarkDelete {
			m.statusbar.SetStatus("Bookmark deleted")
		} else {
			m.statusbar.SetStatus("Bookmark saved")
		}
		return nil
	case d.mode == reportCenterDialog:
		d.lines, d.offset = result.lines, 0
		return nil
	case d.mode == planDialog:
		d.mode, d.plan, d.lines = messageDialog, result.plan, nil
		return nil
	}
	m.dialog = nil
	if m.tableview.Schema() == d.schema && m.tableview.TableName() == d.table {
		cmd := m.loadTable(d.schema, d.table, m.tableview.CurrentPage(), true)
		m.pendingEdit = result.edit
		return cmd
	}
	return nil
}

func (d *dialog) editing() bool {
	return d.mode == sqlPathDialog || d.mode == valueDialog || d.mode == bookmarkMode && d.bookmark.editing()
}

func (m *Model) dialogInput(msg tea.Msg) tea.Cmd {
	d := m.dialog
	k, pressed := msg.(tea.KeyPressMsg)
	key := ""
	if pressed {
		key = k.String()
	}
	if key == "ctrl+c" {
		return tea.Quit
	}
	if key == "ctrl+x" && d.profile != nil && d.profile.partial && m.cancelQuery != nil {
		return m.input(msg)
	}
	if wheel, ok := msg.(tea.MouseWheelMsg); ok {
		if wheel.Button == tea.MouseWheelUp {
			key = "up"
		} else {
			key = "down"
		}
	}
	if d.look != nil {
		return m.quickLookInput(key, msg)
	}
	if d.panes != nil {
		return m.paneInput(msg, key)
	}
	if d.profile != nil && d.profile.overview != nil {
		m.overviewKey(key)
		return nil
	}
	if d.plan != nil {
		m.planKey(key)
		return nil
	}
	if d.export != nil {
		return m.exportInput(msg, key)
	}
	if d.editingTemplate() {
		return m.templateInput(msg, key)
	}
	if d.mode == reportDialog {
		if cmd, handled := m.reportInput(msg, key); handled {
			return cmd
		}
	}
	if d.mode == savingDialog {
		return nil
	}
	if key == "esc" {
		if d.mode == restoreDialog {
			m.dialog = nil
			m.connmanager.SetActive(true)
			if m.cfg.Home {
				m.showHome()
			}
			return m.connmanager.Init()
		}
		if d.cancel != nil {
			d.cancel()
		}
		if d.mode == runDialog {
			m.queryeditor.CancelRun()
			m.statusbar.SetStatus("query cancelled")
		}
		m.dialog = nil
		return nil
	}
	if d.mode == secretGuideDialog {
		return m.secretGuideKey(key)
	}
	if d.mode == sqlPathDialog {
		if cmd, handled := m.pathInput(msg, key); handled {
			return cmd
		}
	}
	if d.mode == bookmarkMode {
		if cmd, handled := m.bookmarkInput(msg, key); handled {
			return cmd
		}
	}
	if d.editing() && key != "pgup" && key != "pgdown" && key != "up" && key != "down" {
		if key == "enter" || (key == "ctrl+n" && d.mode == valueDialog) {
			after := "NULL"
			if key != "ctrl+n" {
				v := d.input.Value()
				d.value = &v
				after = strconv.Quote(v)
			}
			d.mode = commitDialog
			d.title = "Commit one change?"
			d.lines = append(d.lines, "After   "+after)
			d.offset = 0
			return nil
		}
		if _, ok := msg.(tea.MouseMsg); ok {
			return nil
		}
		d.input.SetWidth(max(1, min(m.width-2, 88)-7))
		var cmd tea.Cmd
		d.input, cmd = d.input.Update(msg)
		return cmd
	}
	switch key {
	case "y":
		if d.mode == messageDialog && d.copyText != "" {
			return grid.Copy(d.copyText)
		}
	case "ctrl+y":
		switch d.mode {
		case restoreDialog:
			m.dialog = nil
			return m.resumeSession(d.session)
		case runDialog:
			m.dialog = nil
			return m.executeSQL(m.sqlBuffer, d.sql)
		case closeBufferDialog:
			m.dialog = nil
			return m.closeBuffer(true)
		case clearBufferDialog:
			m.dialog = nil
			m.queryeditor.SetQuery("")
			return nil
		case sqlOverwriteDialog:
			return m.saveSQLFile(d.file.path, d.file.version)
		case commitDialog:
			return m.beginSave(d)
		}
	case "enter", "q":
		if d.mode == formatDialog && key == "enter" {
			m.applyFormat()
			return nil
		}
		if d.mode == messageDialog {
			m.dialog = nil
			return nil
		}
	}
	m.scrollDialog(d, key)
	return nil
}

func (m Model) scrollDialog(d *dialog, key string) {
	switch key {
	case "up", "k":
		d.offset--
	case "down", "j":
		d.offset++
	case "pgup":
		d.offset -= max(1, m.height-9)
	case "pgdown":
		d.offset += max(1, m.height-9)
	case "home", "g":
		d.offset = 0
	case "end", "G":
		d.offset = 1 << 30
	}
	_, _, visible, lines := m.dialogLayout(d)
	d.offset = max(0, min(d.offset, len(lines)-visible))
}

func (m Model) dialogLayout(d *dialog) (w, h, visible int, lines []string) {
	w = max(30, min(m.width-2, 88))
	for _, line := range d.lines {
		lines = append(lines, strings.Split(ansi.Hardwrap(line, w-4, true), "\n")...)
	}
	extra := 6
	if d.profile != nil {
		extra++ // Two scope lines replace the spacer below the title.
	}
	if d.editing() {
		extra += 2
	}
	h = min(max(10, m.height-2), max(3, len(lines))+extra)
	visible = h - extra
	return
}

func (m Model) dialogView(background string) string {
	return m.renderDialog(m.dialog, background)
}

func (m Model) renderDialog(d *dialog, background string) string {
	if d.panes != nil {
		return m.paneDialogView(background)
	}
	if d.mode == exportDialog {
		return m.exportView(background)
	}
	w, h, n, lines := m.dialogLayout(d)
	start := max(0, min(d.offset, len(lines)-n))
	title := components.Title(d.title)
	if m.production {
		if d.mode == runDialog && ansi.StringWidth(title)+6 > w-4 {
			title = components.Title("Run SQL?")
		}
		label := "PROD  "
		if d.mode == secretGuideDialog {
			label = "PROD "
		}
		title = lipgloss.NewStyle().Foreground(theme.Active.Error).Bold(true).Render(label) + title
	}
	hint, inputHint := "esc close", ""
	switch d.mode {
	case sqlPathDialog:
		hint = "enter accept   esc cancel"
	case sqlOverwriteDialog:
		hint = "^Y overwrite   esc cancel"
	case closeBufferDialog, clearBufferDialog:
		hint = "ctrl+y discard  esc cancel"
	case quitBuffersDialog:
		hint = "ctrl+y quit    esc cancel"
	case bookmarkMode:
		hint = d.bookmark.hint(w)
	case secretGuideDialog:
		hint = "F12 retry  ^R reload  esc"
		if d.reference == nil {
			hint = "^R reload   esc close"
		}
		background = components.Surface(m.width, m.height, theme.Active.Bg, "")
	case restoreDialog:
		hint = "ctrl+y restore   esc skip"
	case messageDialog:
		if d.profile != nil && d.profile.overview != nil {
			hint = "esc back  q close"
			if d.profile.partial {
				hint = "esc back  ^X cancel"
			}
		} else if d.profile != nil && d.profile.partial {
			hint = "ctrl+x cancel   esc close"
			if w < 48 {
				hint = "^X cancel  esc"
			}
		} else if d.copyText != "" {
			hint = "y copy SQL   esc close"
		}
	case runDialog:
		hint = "ctrl+y run    esc cancel"
	case formatDialog:
		hint = "enter apply   esc cancel"
	case commitDialog:
		hint = "ctrl+y save   esc cancel"
	case valueDialog:
		hint = "enter preview  ^N NULL  esc cancel"
		if len(hint) > w-4 {
			hint, inputHint = "enter preview  esc cancel", "ctrl+n set NULL"
		}
	case planDialog:
		hint = "esc cancel"
	case savingDialog:
		hint = ""
		if d.export != nil && d.cancel != nil {
			hint = "ctrl+x cancel"
		}
	case reportDialog:
		hint = d.report.hint()
	case templateDialog:
		hint = "esc cancel"
	case templateHistoryDialog:
		hint = d.versionHint()
	case templateReviewDialog:
		hint = "^Y create  tab edit  esc"
		if d.template.Draft().Replacing() {
			hint = "^Y replace  h keep  tab edit"
			if w-4 < len(hint) {
				hint = "^Y replace h keep tab edit"
			}
		}
	}
	scroll := ""
	if len(lines) > n {
		scroll = fmt.Sprintf("%s %d/%d", theme.Symbol("↑↓", "up/down"), start+1, len(lines))
		if ansi.StringWidth(hint+scroll)+2 <= w-4 {
			hint, scroll = components.Across(w-4, hint, scroll), ""
		}
	}
	body := []string{title}
	if d.profile != nil {
		body = append(body, d.profile.header(w-4)...)
	} else {
		body = append(body, "")
	}
	bodyHeight := len(body) + n
	body = append(body, lines[start:min(len(lines), start+n)]...)
	for len(body) < bodyHeight {
		body = append(body, "")
	}
	if d.editing() {
		in := d.input
		in.SetWidth(w - 7)
		in.SetCursor(in.Position())
		body = append(body, components.Muted(inputHint), components.Title("> ")+in.View())
	}
	body = append(body, components.Muted(scroll), components.Muted(hint))
	panel := components.Panel(w, h, true, strings.Join(body, "\n"))
	return overlay(background, panel, m.width, m.height, w, h)
}
