package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
)

type exportStep int

const (
	exportPath exportStep = iota
	exportMasks
	exportReview
)

// Keep the loaded grid intact. The draft and the review both use source
// ordinals, so toggling field order cannot move a mask to another column.
type exportDraft struct {
	step           exportStep
	source, format string
	page           int // one-based, zero for SQL results
	partial        bool
	read           *db.TableRead
	rerun          *sqlRerun
	unavailable    string
	criteria       db.TableQuery
	full, all      bool
	visible        []int
	hidden, masked []bool
	reasons        []string
	writing        sync.Mutex
}

func (m *Model) startExport(source, format string) tea.Cmd {
	e := &exportDraft{format: format}
	var data *db.QueryResult
	var order []render.Column
	switch source {
	case "results":
		e.source = "SQL results"
		data, order = m.queryeditor.Results(), m.queryeditor.ResultColumns()
		e.rerun, e.unavailable = m.resultRerun(data)
	case "page":
		grid, _ := m.tableview.Record()
		data, order = grid.Data, grid.ColumnOrder()
		e.source = render.Cell(m.tableview.Schema() + "." + m.tableview.TableName())
		e.page = m.tableview.CurrentPage() + 1
		e.criteria = m.tableview.Bookmark().Query
		var err error
		e.read, err = m.tableview.FullRead(m.pool)
		if err != nil {
			e.unavailable = render.Cell(err.Error())
		}
	}
	if data == nil || len(data.Columns) == 0 || len(order) != len(data.Columns) {
		m.notify("Export", "No completed result available.")
		return nil
	}
	e.partial = data.Truncated || e.page > 1
	e.hidden, e.masked = make([]bool, len(order)), make([]bool, len(order))
	e.reasons = make([]string, len(order))
	for _, c := range order {
		e.reasons[c.Index] = export.MaskReason(data.Columns[c.Index])
		e.hidden[c.Index] = c.Hidden
		if !c.Hidden {
			e.visible = append(e.visible, c.Index)
		}
	}
	m.dialog = &dialog{
		mode: exportDialog, title: "Export " + strings.ToUpper(format),
		export: e, data: data, input: newInput("path to new file"),
	}
	return m.dialog.input.Focus()
}

func (e *exportDraft) canRead() bool { return e.read != nil || e.rerun != nil }

func (e *exportDraft) rerunning() bool { return e.full && e.rerun != nil }

func (e *exportDraft) fields() []export.Field {
	n := len(e.visible)
	if e.all {
		n = len(e.masked)
	}
	fields := make([]export.Field, n)
	for i := range fields {
		col := i
		if !e.all {
			col = e.visible[i]
		}
		fields[i] = export.Field{Index: col, Mask: e.masked[col]}
	}
	return fields
}

func (m *Model) exportInput(msg tea.Msg, key string) tea.Cmd {
	d, e := m.dialog, m.dialog.export
	if d.mode == savingDialog {
		if (key == "esc" || key == "ctrl+x") && d.cancel != nil {
			d.cancel()
			d.cancel = nil
			d.lines = []string{"Cancelling…"}
		}
		return nil
	}
	if key == "esc" {
		m.dialog = nil
		return nil
	}
	if m.width < 32 || m.height < 12 {
		return nil // The review is hidden behind the resize prompt.
	}
	if e.step == exportPath {
		switch key {
		case "f2":
			if e.canRead() {
				e.full = !e.full
			}
		case "f3":
			e.all = !e.all
		case "f4":
			e.step, d.offset = exportMasks, 0
		case "enter":
			if strings.TrimSpace(d.input.Value()) != "" {
				e.step, d.offset = exportReview, 0
			}
		default:
			if _, mouse := msg.(tea.MouseMsg); !mouse {
				d.input.SetWidth(max(1, min(m.width-2, 88)-7))
				var cmd tea.Cmd
				d.input, cmd = d.input.Update(msg)
				return cmd
			}
		}
		return nil
	}
	fields := e.fields()
	_, n, last := m.exportList(fields)
	d.offset = min(d.offset, last) // a wider review may need fewer lines
	switch key {
	case "left", "backspace":
		e.step, d.offset = exportPath, 0
	case "enter", "f4":
		if e.step == exportMasks {
			e.step, d.offset = exportPath, 0
		} else if key == "f4" {
			e.step, d.offset = exportMasks, 0
		}
	case "a":
		e.acceptSuggestions(fields)
	case "p":
		if e.step == exportMasks {
			m.openExportOverview()
		}
	case "space":
		if e.step == exportMasks {
			i := fields[d.offset].Index
			e.masked[i] = !e.masked[i]
		}
	case "ctrl+y":
		if e.step == exportReview {
			return m.saveExport(fields)
		}
	case "up", "k":
		d.offset--
	case "down", "j":
		d.offset++
	case "pgup":
		d.offset -= n
	case "pgdown":
		d.offset += n
	case "home", "g":
		d.offset = 0
	case "end", "G":
		d.offset = last
	}
	d.offset = max(0, min(d.offset, last))
	return nil
}

func (m *Model) saveExport(fields []export.Field) tea.Cmd {
	d, e := m.dialog, m.dialog.export
	source := *d.data
	source.Truncated = e.partial
	job := export.Grid{Source: &source, Fields: fields}
	if e.rerunning() && !e.rerun.matches(m, d.data) {
		m.notify("Export cancelled", "Target or result changed. Review the result again.")
		return nil
	}
	path, format, owner := d.input.Value(), e.format, m.session
	ctx, cancel := context.WithTimeout(owner, 2*time.Minute)
	d.mode, d.cancel, d.offset = savingDialog, cancel, 0
	d.lines = []string{"Saving…"}
	var progress tea.Cmd
	if e.rerunning() {
		read := *e.rerun
		read.progress = make(chan int, 1)
		source.Columns, job.Full = read.columns, read
		d.lines = read.progressLines(0)
		progress = read.nextProgress(ctx, d)
	} else if e.full {
		job.Full = e.read
	}
	history := m.deliveryHistory()
	m.beginWork(exportWork)
	save := func() tea.Msg {
		e.writing.Lock()
		defer e.writing.Unlock()
		defer cancel()
		count, err := job.Write(ctx, path, format)
		var lines []string
		if err == nil {
			if warning := history.grid(ctx, e, fields, count); warning != "" {
				lines = []string{warning}
			}
		}
		// Route cancellation through the live tab, even after ctx expires.
		return response{owner, dialogResult{owner: d, rows: count, err: err, lines: lines}}
	}
	return tea.Batch(save, progress)
}

// Session cancellation precedes this barrier. A command still queued cannot
// create a file, and a running command finishes cleanup before process exit.
func (e *exportDraft) waitForExport() {
	if e != nil {
		e.writing.Lock()
		e.writing.Unlock()
	}
}

func (m *Model) finishExport(r dialogResult) {
	d := r.owner
	if errors.Is(r.err, context.Canceled) {
		m.running &^= exportWork
		m.notify("Export cancelled", context.Canceled.Error())
		return
	}
	m.finishWork(exportWork, r.err != nil)
	if r.err != nil {
		m.notify(d.title+" · failed", exportFailure(r.err))
		return
	}
	count := db.RowCountLabel(r.rows)
	if d.export.rerunning() {
		count += " (complete rerun)"
	} else if d.export.partial && !d.export.full {
		count += " (partial)"
	}
	m.notify("Export complete", fmt.Sprintf("%s saved to %s", count, d.input.Value()))
	m.dialog.exportMaskReceipt(d.export.fields())
	m.dialog.lines = append(m.dialog.lines, r.lines...)
}
