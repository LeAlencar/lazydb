package tui

import (
	"context"
	"errors"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/reportbuilder"
	"github.com/lealencar/lazydb/internal/tui/components/reporteditor"
)

func (m *Model) openReportBuilder() {
	if m.pool == nil || m.tableview.Blocked() {
		m.notify("Report builder", "Open a table first.")
		return
	}
	b, err := reportbuilder.New(m.pool.Driver(), m.tableview.Schema(), m.tableview.TableName(), m.tableview.LoadedColumns())
	if err != nil {
		m.notify("Report builder", err.Error())
		return
	}
	m.dialog = &dialog{mode: templateDialog, builder: b}
}

// The authoring picker works offline. Only an explicit selection reads SQL.
func (m *Model) openTemplatePicker() tea.Cmd {
	ctx, cancel := context.WithCancel(m.session)
	p := &switcher{title: "Report template editor", source: []paletteEntry{}, loading: true, cancel: cancel}
	m.picker = p
	m.beginWork(searchWork)
	return request(ctx, 5*time.Second, func(context.Context) tea.Msg {
		names, err := reporttemplate.List()
		result := pickerResult{target: p, failed: err != nil}
		if err != nil {
			result.note = "Cannot list report templates"
			return result
		}
		result.entries = []paletteEntry{{title: "New from SQL draft", action: "report-template"}}
		for _, name := range names {
			result.entries = append(result.entries, paletteEntry{title: name, value: name, detail: "edit", action: "report-template"})
		}
		return result
	})
}

type templateEditResult struct {
	owner *dialog
	names []string
	refs  []string
	draft reporttemplate.Draft
	err   error
}

func (d *dialog) editingTemplate() bool {
	return d != nil && (d.mode == templateDialog || d.mode == templateReviewDialog || d.mode == templateHistoryDialog)
}

func (m *Model) editReportTemplate(name string) tea.Cmd {
	var names []string
	for _, e := range m.picker.source {
		if e.value != "" {
			names = append(names, e.value)
		}
	}
	m.closePicker()
	d := &dialog{mode: templateDialog, title: "Opening template", lines: []string{name}}
	m.dialog = d
	if name == "" {
		m.finishTemplateEdit(templateEditResult{owner: d, names: names, draft: reporttemplate.Draft{SQL: m.queryeditor.SQL()}})
		return nil
	}
	ctx, cancel := context.WithCancel(m.session)
	d.cancel = cancel
	return request(ctx, 5*time.Second, func(ctx context.Context) tea.Msg {
		draft, err := reporttemplate.OpenDraft(name)
		result := templateEditResult{owner: d, names: names, draft: draft, err: err}
		if err == nil {
			result.refs = templateReferences(ctx, name)
		}
		return result
	})
}

func (m *Model) finishTemplateEdit(result templateEditResult) {
	d := m.dialog
	if d == nil || d != result.owner {
		return
	}
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
	d.lines, d.offset = nil, 0
	if d.template == nil {
		if result.err == nil {
			d.versionRefs = result.refs
			d.template, result.err = reporteditor.New(result.draft, result.names)
		}
		if result.err != nil {
			m.notify("Cannot edit template", result.err.Error())
		}
		return
	}
	if result.err != nil {
		d.template.SaveFailed(result.err)
		return
	}
	m.dialog = nil
	m.statusbar.SetStatus("Saved " + result.draft.Name + " · Ctrl+K Saved reports")
}

func (m *Model) templateInput(msg tea.Msg, key string) tea.Cmd {
	d := m.dialog
	if d.mode == templateHistoryDialog {
		return m.versionKey(key)
	}
	if d.cancel != nil {
		if key == "esc" || key == "ctrl+x" {
			d.cancel()
			if d.template == nil {
				m.dialog = nil
			} else {
				d.title = "Cancelling save"
			}
		}
		return nil
	}
	if key == "esc" {
		m.dialog = nil
		return nil
	}
	if m.width < 32 || m.height < 12 {
		return nil
	}
	if d.builder != nil && d.template == nil {
		if !d.builder.Key(key, m.width, m.height-1) {
			return nil
		}
		draft := d.builder.Draft()
		ctx, cancel := context.WithCancel(m.session)
		d.title, d.cancel = "Opening editor", cancel
		return request(ctx, 5*time.Second, func(context.Context) tea.Msg {
			names, err := reporttemplate.List()
			return templateEditResult{owner: d, draft: draft, names: names, err: err}
		})
	}
	if d.mode == templateReviewDialog {
		switch key {
		case "tab", "shift+tab":
			d.mode, d.lines, d.offset = templateDialog, nil, 0
		case "h":
			if d.template.Draft().Replacing() {
				d.toggleVersion()
			}
		case "ctrl+y":
			return m.saveReportTemplate()
		default:
			m.scrollDialog(d, key)
		}
		return nil
	}
	if key == "ctrl+b" && d.builder != nil {
		if d.builder.Back(d.template.Draft()) {
			d.template = nil
		} else {
			d.template.SaveFailed(errors.New("SQL changed. Undo your SQL edits to return to the builder."))
		}
		return nil
	}
	if key == "ctrl+p" {
		if lines := d.template.Review(); lines != nil {
			d.mode, d.title, d.lines = templateReviewDialog, "Create template?", lines
			if d.template.Draft().Replacing() {
				d.title = "Replace template?"
				d.keepVersion = false
				header := append([]string{d.retentionLabel()}, d.versionRefs...)
				d.lines = append(header, lines...)
			}
		}
		return nil
	}
	d.template.Update(msg, m.width, m.height)
	return nil
}

func (m *Model) saveReportTemplate() tea.Cmd {
	d := m.dialog
	draft, owner := d.template.Draft(), m.session
	keep := draft.Replacing() && d.keepVersion
	ctx, cancel := context.WithTimeout(owner, 10*time.Second)
	d.mode, d.title, d.lines, d.offset, d.cancel = templateDialog, "Saving template", []string{draft.Name}, 0, cancel
	return func() tea.Msg {
		defer cancel()
		var err error
		if keep {
			err = draft.SaveVersion(ctx)
		} else {
			err = draft.Save(ctx)
		}
		if errors.Is(err, context.Canceled) {
			err = errors.New("Save cancelled. Your edits are still here.")
		}
		// Report the actual outcome even if Esc followed publication.
		return response{owner, templateEditResult{owner: d, draft: draft, err: err}}
	}
}

func (m Model) templateView() string {
	bar, _ := m.workspaceBar()
	d := m.dialog
	if d.cancel != nil || d.mode == templateReviewDialog || d.mode == templateHistoryDialog {
		return m.dialogView(bar + "\n" + components.Surface(m.width, m.height-1, theme.Active.Bg, ""))
	}
	if d.template == nil {
		return bar + "\n" + d.builder.View(m.width, m.height-1)
	}
	return bar + "\n" + d.template.View(m.width, m.height-1)
}
