package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"

	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

type paneManager struct {
	layouts            []paneLayout
	row                int
	action, name, note string
}

func (m *Model) openPaneLayouts() {
	path, err := m.paneLayoutPath()
	if err != nil {
		m.notify("Pane layouts", err.Error())
		return
	}
	layouts, err := m.readPaneLayouts(path)
	if err != nil {
		m.notify("Pane layouts", "Cannot read layouts. Check file version, values and permissions.")
		return
	}
	m.dialog = &dialog{mode: paneLayoutDialog, panes: &paneManager{layouts: layouts}}
}

func (m *Model) paneInput(msg tea.Msg, key string) tea.Cmd {
	p := m.dialog.panes
	if key == "ctrl+x" && m.queryeditor.Running() {
		return m.input(msg)
	}
	if key == "esc" {
		if p.action != "" {
			p.action, p.name, p.note = "", "", ""
		} else {
			m.dialog = nil
		}
		return nil
	}
	if p.action == "Remove" {
		if key == "ctrl+y" {
			m.commitPanes(p)
		}
		return nil
	}
	if p.action != "" {
		if key == "enter" {
			m.commitPanes(p)
		} else {
			p.editName(msg, key)
		}
		return nil
	}
	last := len(p.layouts) - 1
	switch key {
	case "up":
		p.row = max(0, p.row-1)
	case "down":
		p.row = max(0, min(last, p.row+1))
	case "s":
		p.note = ""
		if len(p.layouts) >= maxPaneLayouts {
			p.note = "Limit of 32 layouts"
		} else {
			p.action = "Save"
		}
	case "r", "d", "enter":
		if last < 0 {
			return nil
		}
		p.note = ""
		switch key {
		case "r":
			p.action = "Rename"
		case "d":
			p.action = "Remove"
		case "enter":
			m.applyPanes(p.layouts[p.row])
			m.dialog = nil
		}
	case "o", "e", "i":
		p.note = ""
		switch key {
		case "o":
			m.panes.Beside = !m.panes.Beside
		case "e":
			next := slices.Index(paneEditorShares, m.panes.EditorPercent) + 1
			m.panes.EditorPercent = paneEditorShares[next%len(paneEditorShares)]
		case "i":
			m.panes.HideInspector = !m.panes.HideInspector
		}
		m.snapLayout()
	case "0":
		m.resetPanes()
		m.dialog = nil
	}
	return nil
}

func (p *paneManager) editName(msg tea.Msg, key string) {
	var text string
	switch v := msg.(type) {
	case tea.PasteMsg:
		text = v.Content
	case tea.KeyPressMsg:
		text = v.Text
		switch key {
		case "ctrl+u":
			p.name = ""
		case "backspace":
			last := 0
			for g := uniseg.NewGraphemes(p.name); g.Next(); {
				last, _ = g.Positions()
			}
			p.name = p.name[:last]
		}
	default:
		return
	}
	if len(p.name)+len(text) > 128 || render.Cell(text) != text || ansi.StringWidth(p.name+text) > 24 {
		p.note = "Use up to 24 cells"
		return
	}
	p.name, p.note = p.name+text, ""
}

// Copy first. A failed save must leave both the selected preset and the
// shared in-memory collection unchanged.
func (m *Model) commitPanes(p *paneManager) {
	if p.action != "Remove" {
		if !validPaneName(p.name) {
			p.note = "Choose a valid name"
			return
		}
		for _, item := range p.layouts {
			if item.Name == p.name {
				p.note = "Name already used"
				return
			}
		}
	}
	next, row := slices.Clone(p.layouts), p.row
	switch p.action {
	case "Save":
		row = len(next)
		next = append(next, m.capturePanes(p.name))
	case "Rename":
		next[row].Name = p.name
	case "Remove":
		next = slices.Delete(next, row, row+1)
		row = max(0, min(row, len(next)-1))
	}
	if err := m.writePaneLayouts(p.layouts, next); err != nil {
		p.note = err.Error()
		return
	}
	p.layouts, p.row = next, row
	p.action, p.name, p.note = "", "", ""
}

func (m Model) paneDialogView(background string) string {
	p := m.dialog.panes
	w, h := min(68, m.width-2), min(18, m.height-2)
	width := w - 4
	kind, scope := "memory", "Local · no client"
	if m.cfg.RememberPanes {
		kind = "disk"
	}
	if m.clientName != "" {
		scope = "Client · " + render.Cell(m.clientName)
	}
	title := "Pane layouts · " + kind
	if m.production {
		title = "PROD " + title
	}
	orientation, share, inspector := "below", "auto", "on"
	if m.panes.Beside {
		orientation = "beside"
	}
	if m.panes.EditorPercent > 0 {
		share = fmt.Sprintf("%d%%", m.panes.EditorPercent)
	}
	if m.panes.HideInspector {
		inspector = "off"
	}
	status := fmt.Sprintf("o %s  e %s  i %s", orientation, share, inspector)
	if m.queryeditor.Running() {
		status = "running · ctrl+x cancel"
		if data, _ := m.queryeditor.SelectedResult(); data != nil {
			status = "partial · ctrl+x cancel"
		}
	} else if data := m.queryeditor.Results(); data != nil && data.Truncated {
		scope = components.Across(width, ansi.Truncate(scope, width-11, "…"), "truncated")
	}
	lines := []string{components.Title(title), scope, components.Muted(status)}
	add := func(s string) { lines = append(lines, s) }
	if p.action == "" {
		rows := h - 9
		first := max(0, min(p.row-rows/2, len(p.layouts)-rows))
		if len(p.layouts) == 0 {
			add("No saved layouts")
		}
		for i := first; i < min(len(p.layouts), first+rows); i++ {
			item := p.layouts[i]
			detail := "below"
			if item.Beside {
				detail = "beside"
			}
			line := components.Across(width-2, item.Name, detail)
			if i == p.row {
				add(components.Title(theme.Symbol("› ", "> ") + line))
			} else {
				add("  " + line)
			}
		}
		for len(lines) < h-6 {
			add("")
		}
		add(p.note)
		add("s save  r rename  d remove")
		add("o orient  e size  i insp.")
		add("0 reset  enter apply  esc")
	} else {
		if p.action != "Save" {
			add(p.layouts[p.row].Name)
		}
		if p.action == "Remove" {
			add("Remove this layout?")
		} else {
			add(p.action + " · new name")
			add(">" + p.name + theme.Symbol("▏", "_"))
		}
		for len(lines) < h-4 {
			add("")
		}
		add(p.note)
		if p.action == "Remove" {
			add("ctrl+y remove  esc back")
		} else {
			add("enter accept  esc back")
		}
	}
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "…")
	}
	content := components.Panel(w, h, true, strings.Join(lines, "\n"))
	return overlay(background, content, m.width, m.height, w, h)
}
