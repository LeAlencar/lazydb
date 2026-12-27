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

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/plan"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/grid"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
)

type dialogMode int

const (
	messageDialog dialogMode = iota
	restoreDialog
	runDialog
	valueDialog
	commitDialog
	exportDialog
	planDialog
	savingDialog
	formatDialog
	bookmarkMode
)

type dialog struct {
	mode          dialogMode
	title         string
	lines         []string
	offset        int
	input         textinput.Model
	cancel        context.CancelFunc
	sql, format   string
	copyText      string
	edit          *queryeditor.FormatEdit
	profile       *columnProfile
	data          *db.QueryResult
	row, col      int
	schema, table string
	value         *string
	session       *savedSession
	bookmark      *bookmarkDialog
}

type dialogResult struct {
	owner *dialog
	lines []string
	edit  *db.CellEdit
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
		lines, err := plan.Inspect(ctx, pool, sql)
		return dialogResult{owner: d, lines: lines, err: err}
	})
}

func (m *Model) confirmSQL(sql string) {
	lines := []string{m.statusbar.Connection(), ""}
	for _, line := range strings.Split(sql, "\n") {
		lines = append(lines, render.Cell(line))
	}
	m.dialog = &dialog{mode: runDialog, title: "Run SQL on production?", sql: sql, lines: lines}
}

func (m *Model) beginSQL() context.Context {
	m.demoResults = false
	m.tableview.ClearFilter()
	ctx, cancel := context.WithCancel(m.session)
	m.cancelQuery = cancel
	m.beginWork(sqlWork)
	m.statusbar.SetRunning("running · ctrl+x cancel")
	return ctx
}

func (m *Model) executeSQL(sql string) tea.Cmd {
	ctx := m.beginSQL()
	var save tea.Cmd
	if m.cfg.History && !(m.dsn == db.DemoDSN && sql == db.DemoQuery) {
		store := m.queries
		save = request(m.session, 5*time.Second, func(context.Context) tea.Msg {
			return historyResult{err: store.Add(sql)}
		})
	}
	return tea.Batch(executeUserQueryCmd(ctx, sql, m.pool.ExecuteBatches), m.queryeditor.Init(), save)
}

func (m *Model) startExport(source, format string) tea.Cmd {
	data := m.queryeditor.Results()
	visible := m.queryeditor.VisibleColumns()
	label := "SQL results"
	if source == "page" {
		grid, _ := m.tableview.Record()
		data, visible = grid.Data, grid.ColumnCount()
		label = fmt.Sprintf("Table page %d", m.tableview.CurrentPage()+1)
	}
	if data == nil || len(data.Columns) == 0 {
		m.notify("Export", "No result available.")
		return nil
	}
	scope := fmt.Sprintf("%s · %d rows", label, len(data.Rows))
	if data.Truncated {
		scope += " · truncated"
	}
	d := &dialog{mode: exportDialog, title: "Export " + format, format: format, data: data, input: newInput("path to new file"), lines: []string{scope, "Existing files are preserved."}}
	if visible < len(data.Columns) {
		d.lines = append([]string{"Includes hidden columns."}, d.lines...)
	}
	m.dialog = d
	return d.input.Focus()
}

func (m *Model) startEdit() tea.Cmd {
	g, _ := m.tableview.Record()
	if m.pool == nil || m.dsn == db.DemoDSN || !m.tableview.DataActive() || g.Data == nil || len(g.Data.Rows) == 0 {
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
	pool, path := m.pool, d.input.Value()
	if d.mode == exportDialog && path == "" {
		return nil
	}
	d.mode = savingDialog
	if d.format != "" {
		m.beginWork(exportWork)
	}
	d.offset = 0
	d.lines = []string{"Saving…"}
	return request(m.session, 30*time.Second, func(ctx context.Context) tea.Msg {
		if d.format != "" {
			return dialogResult{owner: d, err: export.Write(path, d.format, d.data)}
		}
		edit, err := db.EditCellReturning(ctx, pool, d.schema, d.table, d.data, d.row, d.col, d.value)
		return dialogResult{owner: d, edit: edit, err: err}
	})
}

func (m *Model) finishDialog(result dialogResult) tea.Cmd {
	d := m.dialog
	if d != result.owner || d == nil {
		return nil
	}
	if d.format != "" {
		m.finishWork(exportWork, result.err != nil)
	}
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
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
	case d.mode == planDialog:
		d.mode = messageDialog
		d.lines = result.lines
		d.offset = 0
	case d.format != "":
		m.notify("Export complete", fmt.Sprintf("%s saved to %s", db.RowCountLabel(len(d.data.Rows)), d.input.Value()))
	default:
		m.dialog = nil
		if m.tableview.Schema() == d.schema && m.tableview.TableName() == d.table {
			cmd := m.loadTable(d.schema, d.table, m.tableview.CurrentPage(), true)
			m.pendingEdit = result.edit
			return cmd
		}
	}
	return nil
}

func (d *dialog) editing() bool {
	return d.mode == exportDialog || d.mode == valueDialog || d.mode == bookmarkMode && d.bookmark.editing()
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
	if d.mode == savingDialog {
		return nil
	}
	if key == "esc" {
		if d.mode == restoreDialog {
			m.dialog = nil
			m.connmanager.SetActive(true)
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
	if wheel, ok := msg.(tea.MouseWheelMsg); ok {
		if wheel.Button == tea.MouseWheelUp {
			key = "up"
		} else {
			key = "down"
		}
	}
	if d.mode == bookmarkMode {
		if cmd, handled := m.bookmarkInput(msg, key); handled {
			return cmd
		}
	}
	if d.editing() && key != "pgup" && key != "pgdown" && key != "up" && key != "down" {
		if key == "enter" || (key == "ctrl+n" && d.mode == valueDialog) {
			if d.mode == exportDialog {
				return m.beginSave(d)
			}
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
			return m.executeSQL(d.sql)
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
	_, _, visible, lines := m.dialogLayout()
	d.offset = max(0, min(d.offset, len(lines)-visible))
	return nil
}

func (m Model) dialogLayout() (w, h, visible int, lines []string) {
	d := m.dialog
	w = max(30, min(m.width-2, 88))
	for _, line := range d.lines {
		lines = append(lines, strings.Split(ansi.Hardwrap(line, w-4, true), "\n")...)
	}
	extra := 6
	if d.editing() {
		extra += 2
	}
	h = min(max(10, m.height-2), max(3, len(lines))+extra)
	visible = h - extra
	return
}

func (m Model) dialogView(background string) string {
	d := m.dialog
	w, h, n, lines := m.dialogLayout()
	start := max(0, min(d.offset, len(lines)-n))
	title := components.Title(d.title)
	if m.production {
		title = lipgloss.NewStyle().Foreground(theme.Active.Error).Bold(true).Render("PROD  ") + title
	}
	hint := "esc close"
	switch d.mode {
	case bookmarkMode:
		hint = d.bookmark.hint(w)
	case restoreDialog:
		hint = "ctrl+y restore   esc skip"
	case messageDialog:
		if d.profile != nil && d.profile.partial {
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
		hint = "enter preview  ^N NULL  esc"
	case exportDialog:
		hint = "enter save    esc cancel"
	case planDialog:
		hint = "esc cancel"
	case savingDialog:
		hint = ""
	}
	if len(lines) > n {
		if w < 48 {
			hint = strings.NewReplacer("ctrl+", "^", "   ", " ", "esc cancel", "esc", "preview", "view").Replace(hint)
		}
		hint = components.Across(w-4, hint, fmt.Sprintf("↑↓ %d/%d", start+1, len(lines)))
	}
	body := []string{title}
	if d.profile != nil {
		body = append(body, d.profile.header(w-4)...)
	} else {
		body = append(body, "")
	}
	body = append(body, lines[start:min(len(lines), start+n)]...)
	for len(body) < n+2 {
		body = append(body, "")
	}
	if d.editing() {
		in := d.input
		in.SetWidth(w - 7)
		in.SetCursor(in.Position())
		body = append(body, "", components.Title("> ")+in.View())
	}
	for len(body) < h-3 {
		body = append(body, "")
	}
	body = append(body, components.Muted(hint))
	panel := components.Panel(w, h, true, strings.Join(body, "\n"))
	return overlay(background, panel, m.width, m.height, w, h)
}
