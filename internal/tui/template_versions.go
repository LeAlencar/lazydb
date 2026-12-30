package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/lealencar/lazydb/internal/schedule"
)

func templateReferences(ctx context.Context, name string) []string {
	names, err := reporttemplate.ListPresets()
	partial := err != nil
	var presets []string
	for _, n := range names {
		if ctx.Err() != nil {
			partial = true
			break
		}
		target, err := reporttemplate.PresetReport(n)
		if err != nil {
			partial = true
		} else if strings.EqualFold(target, name) {
			presets = append(presets, n)
		}
	}
	jobs, err := schedule.TemplateReferences(ctx, name, presets)
	labels := func(names []string) string {
		if len(names) == 0 {
			return "none found"
		}
		return strings.Join(names, ", ")
	}
	lines := []string{"Presets  " + labels(presets), "Schedules  " + labels(jobs)}
	if partial || err != nil {
		lines = append(lines, "Some local references could not be read.")
	}
	return lines
}

func (m *Model) openVersionPicker() tea.Cmd {
	ctx, cancel := context.WithCancel(m.session)
	p := &switcher{title: "Report template history", source: []paletteEntry{}, loading: true, cancel: cancel}
	m.picker = p
	m.beginWork(searchWork)
	return request(ctx, 5*time.Second, func(context.Context) tea.Msg {
		names, err := reporttemplate.ListHistories()
		result := pickerResult{target: p, failed: err != nil}
		switch {
		case err != nil:
			result.note = "Cannot list private template history"
		case len(names) == 0:
			result.note = "No versions · press h on a replacement review"
		default:
			for _, name := range names {
				result.entries = append(result.entries, paletteEntry{title: name, value: name, detail: "review", action: "report-versions"})
			}
		}
		return result
	})
}

type templateVersions struct {
	name    string
	history *reporttemplate.History
	current reporttemplate.Draft
	refs    []string
	index   int
	confirm string
}

type templateVersionResult struct {
	owner    *dialog
	versions *templateVersions
	status   string
	err      error
}

func (m *Model) openTemplateVersions(name string) tea.Cmd {
	ctx, cancel := context.WithCancel(m.session)
	d := &dialog{mode: templateHistoryDialog, title: "Opening versions", lines: []string{name}, cancel: cancel}
	m.dialog = d
	return request(ctx, 10*time.Second, func(ctx context.Context) tea.Msg {
		history, err := reporttemplate.OpenHistory(name)
		if err != nil {
			return templateVersionResult{owner: d, err: err}
		}
		// A removed or moved template still has deletable history.
		current, _ := reporttemplate.OpenDraft(name)
		v := &templateVersions{name: name, history: history, current: current, refs: templateReferences(ctx, name)}
		return templateVersionResult{owner: d, versions: v, err: ctx.Err()}
	})
}

func (m *Model) finishTemplateVersion(result templateVersionResult) {
	d := m.dialog
	if d == nil || d != result.owner {
		return
	}
	d.cancel()
	d.cancel = nil
	switch {
	case result.err != nil:
		m.notify("Template history", result.err.Error())
	case result.versions != nil:
		d.versions = result.versions
		d.showVersion()
	default:
		m.dialog = nil
		m.statusbar.SetStatus(result.status)
	}
}

func (d *dialog) showVersion() {
	v := d.versions
	d.offset, d.keepVersion, v.confirm = 0, false, ""
	d.title = fmt.Sprintf("Version %d/%d", v.index+1, v.history.Len())
	d.lines = append([]string{v.label()}, v.refs...)
	if !v.current.Replacing() {
		d.lines = append(d.lines, "Current template missing or unreadable. Restore unavailable.", "Selected SQL")
		for line := range strings.SplitSeq(v.history.Version(v.index).SQL, "\n") {
			d.lines = append(d.lines, render.Cell(line))
		}
		return
	}
	d.lines = append(d.lines, versionDiff(v.current.SQL, v.history.Version(v.index).SQL)...)
	d.lines = append(d.lines, "End of review · r restore")
}

func (v *templateVersions) label() string {
	return v.name + " · " + v.history.Version(v.index).Saved.UTC().Format(time.RFC3339)
}

func (d *dialog) retentionLabel() string {
	if d.keepVersion {
		return fmt.Sprintf("History ON · keep old SQL in plain text (last %d). Press h to disable.", reporttemplate.MaxVersions)
	}
	return "History off · h to keep the old SQL in plain text"
}

func (d *dialog) toggleVersion() {
	d.keepVersion = !d.keepVersion
	d.lines[0] = d.retentionLabel()
	d.offset = 0
}

func (d *dialog) versionHint() string {
	switch {
	case d.cancel != nil:
		return "esc cancel"
	case d.versions.confirm == "delete":
		return "^Y delete all  esc back"
	case d.versions.confirm == "restore":
		return "^Y restore  h keep  esc"
	default:
		return "tab cycle  ^D delete  esc"
	}
}

func (m *Model) versionKey(key string) tea.Cmd {
	d := m.dialog
	v := d.versions
	if d.cancel != nil {
		if key == "esc" || key == "ctrl+x" {
			d.cancel()
			if v == nil {
				m.dialog = nil
			} else {
				d.title = "Cancelling…"
			}
		}
		return nil
	}
	if key == "esc" {
		if v.confirm != "" {
			d.showVersion()
		} else {
			m.dialog = nil
		}
		return nil
	}
	if m.width < 32 || m.height < 12 {
		return nil
	}
	if v.confirm != "" {
		switch key {
		case "ctrl+y":
			return m.commitVersion()
		case "h":
			if v.confirm == "restore" {
				d.toggleVersion()
			}
		default:
			m.scrollDialog(d, key)
		}
		return nil
	}
	switch key {
	case "tab", "shift+tab":
		delta := 1
		if key == "shift+tab" {
			delta = -1
		}
		v.index = (v.index + v.history.Len() + delta) % v.history.Len()
		d.showVersion()
	case "ctrl+d":
		v.confirm, d.title, d.offset = "delete", "Delete history?", 0
		d.lines = []string{v.name, fmt.Sprintf("Delete all %d retained versions. The current SQL stays unchanged.", v.history.Len())}
	case "r":
		if !v.current.Replacing() {
			return nil
		}
		_, _, visible, lines := m.dialogLayout(d)
		if d.offset+visible < len(lines) {
			d.title = "Review to end first"
			return nil
		}
		v.confirm, d.title, d.offset = "restore", fmt.Sprintf("Restore version %d?", v.index+1), 0
		d.lines = append([]string{d.retentionLabel(), v.label(), "Replace current SQL for all profiles. No SQL will run."}, v.refs...)
	default:
		m.scrollDialog(d, key)
	}
	return nil
}

func (m *Model) commitVersion() tea.Cmd {
	d, owner := m.dialog, m.session
	v, keep := *d.versions, d.keepVersion
	ctx, cancel := context.WithTimeout(owner, 10*time.Second)
	d.cancel, d.title, d.lines, d.offset = cancel, "Updating history", []string{v.name}, 0
	return func() tea.Msg {
		defer cancel()
		result := templateVersionResult{owner: d}
		switch v.confirm {
		case "restore":
			result.err = v.history.Restore(ctx, v.current, v.index, keep)
			result.status = "Restored " + v.name
		case "delete":
			result.err = v.history.Delete(ctx)
			result.status = "Deleted history for " + v.name
		}
		if errors.Is(result.err, context.Canceled) {
			result.err = errors.New("template history update cancelled")
		}
		return response{owner, result}
	}
}
