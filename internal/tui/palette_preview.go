package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

// Only describe the highlighted action. History titles contain SQL, filter
// labels can contain cell values and entry values can be executable payloads.
// Opt in to public labels individually, never fall back to the whole entry.
type actionPreview struct {
	target, scope, effect, shortcut string
	production, readOnly            bool
}

func (m Model) palettePreview(e paletteEntry) actionPreview {
	switch e.action {
	case "template-history":
		return actionPreview{target: "Report template history", scope: "Local files", effect: "List saved versions offline"}
	case "report-versions":
		return actionPreview{target: e.title, scope: "Local files", effect: "Review SQL and parameters"}
	case "location", "location-client", "location-profile", "location-schema", "location-table", "location-record", "location-visit":
		p := actionPreview{target: e.title, scope: m.locationScope(80), production: m.production, readOnly: m.readOnly()}
		switch e.action {
		case "location":
			p.effect, p.shortcut = "Browse this location", e.detail
		case "location-visit":
			p.effect = "Reload " + e.detail
		default:
			p.effect = "Show " + e.detail
		}
		return p
	case "agent-inbox":
		return actionPreview{target: "Agent Inbox", scope: m.inbox.mode(), effect: "View pending MCP requests"}
	case "report-editor":
		return actionPreview{target: "Report template editor", scope: "Local files", effect: "Create or edit offline"}
	case "report-template":
		effect := "Edit without running"
		if e.value == "" {
			effect = "Copy draft without running"
		}
		return actionPreview{target: e.title, scope: "Local files", effect: effect}
	case "health":
		return actionPreview{target: e.title, scope: "Saved profiles", effect: "Select profiles offline"}
	case "connect":
		return actionPreview{target: "Connections", scope: "Saved profiles", effect: "Choose a connection", shortcut: e.detail}
	case "compare-environments":
		return actionPreview{target: "Compare environments", scope: "Saved profiles", effect: "Choose two profiles offline"}
	case "client-list":
		return actionPreview{target: "Clients", scope: "Saved profiles", effect: "Browse client workspaces", shortcut: e.detail}
	case "client-manage":
		return actionPreview{target: "Clients", scope: "Local configuration", effect: "Review client changes"}
	case "client-browse":
		return actionPreview{target: e.title, scope: "Client", effect: "Browse without connecting"}
	case "client-open":
		p := actionPreview{target: e.value, scope: m.picker.client, effect: "Connect in a new tab"}
		if i, err := m.cfg.Find(e.value); err == nil {
			c := m.cfg.Connections[i]
			p.production, p.readOnly = c.Production, readOnlyDriver(c.Engine().ID)
		}
		return p
	case "client-blocked":
		return actionPreview{target: e.title, scope: m.picker.client, effect: "Check client references"}
	case "client-report":
		return actionPreview{target: e.title, scope: m.picker.client, effect: "Show parameters offline"}
	case "client-query":
		if m.picker.client != m.clientName || m.pinned(m.workspace) {
			return actionPreview{target: e.title, scope: m.picker.client, effect: "Select client tab first"}
		}
	case "theme", "vim", "appearance", "preset":
		p := actionPreview{target: e.title, scope: "All tabs", effect: "Apply for this session"}
		if e.action == "theme" {
			p.shortcut = e.detail
		}
		return p
	case "edit-theme":
		return actionPreview{target: "Appearance", scope: "All tabs", effect: "Open the theme editor"}
	case "help":
		return actionPreview{target: "Keyboard shortcuts", scope: "Browser", effect: "Show key bindings", shortcut: e.detail}
	case "tab":
		// Read the destination's live guards, even when the list is cached.
		m.workspace = m.tabs[e.tab] // local model copy
	}
	p := actionPreview{scope: m.bookmarkProfile(), production: m.production, readOnly: m.readOnly()}
	p.target, p.effect, p.shortcut = m.workspaceAction(e)
	return p
}

// The detail field doubles as a description in some pickers. Only use it
// as a shortcut for commands with an actual (possibly remapped) binding.
func (m Model) workspaceAction(e paletteEntry) (target, effect, shortcut string) {
	table := render.Cell(m.tableview.Schema() + "." + m.tableview.TableName())
	column := func() string {
		if name, ok := m.tableview.Column(); ok {
			return table + "." + render.Cell(name)
		}
		return table
	}
	grid := table
	if m.activePanel == panelQuery && m.queryeditor.Browsing() {
		grid = "SQL results"
	}
	switch e.action {
	case "tab":
		target, effect = fmt.Sprintf("Tab %d", e.tab+1), "Switch to this tab"
		if m.tableview.TableName() != "" {
			target += " · " + table
		}
		if e.tab == m.current {
			effect = "Return to the current tab"
		}
		if e.tab < 9 {
			shortcut = fmt.Sprintf("ctrl+b %d", e.tab+1)
		}
		return target, effect, shortcut
	case "new":
		return "New tab", "Open another connection", e.detail
	case "secret-guide":
		return "Current tab", "Review secret retry offline", ""
	case "reconnect":
		return "Current tab", "Reconnect, clear results", e.detail
	case "snippet", "client-query":
		return e.title, "Insert SQL without running", ""
	case "history":
		if !m.cfg.History {
			return "SQL history", "Show history settings", e.detail
		}
		return "SQL history", "Browse saved SQL", e.detail
	case "restore":
		if m.path != "" || m.dirty() {
			return "Saved SQL", "Open in a new SQL buffer", ""
		}
		return "Saved SQL", "Load draft without running", ""
	case "bookmarks":
		return "Query bookmarks", "Browse local bookmarks", e.detail
	case "review-bookmark":
		return e.bookmark.Name, "Review before open or run", ""
	case "save-bookmark":
		return m.label(), "Review local bookmark", ""
	case "reports":
		return "Saved reports", "List report templates", ""
	case "report-builder":
		return table, "Build a template offline", ""
	case "report-center":
		return "Report Center", "Browse local outcomes", ""
	case "report":
		return e.title, "Review inputs and masks", ""
	case "statement":
		if m.production {
			return "Selection or statement", "Review SQL before running", e.detail
		}
		return "Selection or statement", "Run SQL in this tab", e.detail
	case "jump-error":
		return m.label(), "Reveal SQL error marker", e.detail
	case "expand-selection":
		return m.label(), "Select enclosing SQL", e.detail
	case "shrink-selection":
		return m.label(), "Restore prior selection", e.detail
	case "page", "results":
		target = "Loaded SQL results"
		if e.action == "page" {
			target = fmt.Sprintf("Page %d · %s", m.tableview.CurrentPage()+1, table)
		}
		return target, "Review " + strings.ToUpper(e.value) + " and masks", ""
	case "sql":
		return m.label(), "Focus the SQL editor", e.detail
	case "sql-focus":
		if m.queryeditor.FocusMode() {
			return m.label(), "Restore the tab layout", ""
		}
		if m.queryeditor.Browsing() {
			return m.label(), "Show only SQL results", ""
		}
		return m.label(), "Show only the SQL editor", ""
	case "next-occurrence":
		return m.label(), "Select another match", e.detail
	case "clear-cursors":
		return m.label(), "Keep the primary cursor", e.detail
	case "external-editor":
		return m.label(), "Edit a temporary SQL file", e.detail
	case "complete":
		return m.label(), "Suggest SQL at the caret", e.detail
	case "plan":
		return m.label(), "Request an estimated plan", e.detail
	case "format":
		return m.label(), "Review formatted SQL", e.detail
	case "buffer-select":
		b := m.buffers[e.tab]
		if b.review != "" {
			return b.label(), "Resume pending SQL review", ""
		}
		return b.label(), "Switch SQL buffers", ""
	case "buffer-new":
		return "SQL buffers", "Start an empty draft", e.detail
	case "buffer-switch":
		return "SQL buffers", "Choose an open draft", e.detail
	case "buffer-open":
		return "SQL buffers", "Choose a file to open", e.detail
	case "buffer-save", "buffer-save-as":
		if e.action == "buffer-save" && m.path != "" {
			return m.label(), "Write SQL to this file", e.detail
		}
		return m.label(), "Choose a file to save", e.detail
	case "buffer-close":
		if m.dirty() {
			return m.label(), "Confirm discarding edits", e.detail
		}
		return m.label(), "Close this SQL buffer", e.detail
	case "catalog":
		return "Catalog", "Search database metadata", e.detail
	case "refresh-catalog":
		return "Catalog", "Reload schemas and tables", ""
	case "favorites":
		return "Favorites", "Browse starred items", e.detail
	case "star":
		return e.table.Schema + "." + e.table.Table, e.title, "ctrl+s"
	case "table":
		if e.isView {
			return e.title, "Load the first view page", ""
		}
		return e.title, "Load the first table page", ""
	case "column", "index":
		return e.title, "Open and focus the " + e.action, ""
	case "view":
		return table, "Show " + e.title, e.detail
	case "trail":
		return "Navigation history", "Choose a previous table", e.detail
	case "back":
		return e.title, "Reload " + e.detail, ""
	case "refresh":
		return table, "Reload the current page", e.detail
	case "follow":
		return column(), "Load the parent record", e.detail
	case "children":
		return table, "Find child relationships", e.detail
	case "child":
		return e.title, "Load matching child rows", ""
	case "relationships", "diagram":
		return table, "Load foreign key metadata", ""
	case "edit":
		return column(), "Review a one-cell update", e.detail
	case "preview":
		return table, "Show SQL and parameters", e.detail
	case "result-sql":
		return "SQL results", "Show the submitted SQL", m.keyLabel["V"]
	case "compare-drafts":
		return "SQL drafts", "Compare text and captured rows", ""
	case "compare-results":
		return "SQL results", "Compare loaded results", e.detail
	case "filter":
		return column(), "Choose a filter condition", e.detail
	case "filters":
		return table, "Choose a filter to remove", e.detail
	case "drop-filter":
		return table, "Remove filter and reload", ""
	case "match":
		return column(), "Reload matching rows", e.detail
	case "sort":
		return column(), "Change sort and reload", e.detail
	case "clear":
		return table, "Clear criteria and reload", e.detail
	case "pin":
		return column(), "Toggle the pinned column", e.detail
	case "reset-layout":
		return table, "Reset columns and pin", ""
	case "columns":
		return grid, "Choose visible columns", e.detail
	case "sample-overview":
		return grid, "Compare visible columns", ""
	case "global":
		return "Global search", "Find tabs, queries and objects", e.detail
	case "home":
		return "Home", "Browse profiles and favorites", e.detail
	case "buffer-pair":
		return m.buffers[e.tab].label(), "Open beside current draft", ""
	case "buffer-split":
		if m.split.other != nil {
			return "SQL panes", e.title, e.detail
		}
		if len(m.buffers) == 1 {
			return "SQL panes", "Start a second draft", e.detail
		}
		return "SQL panes", "Choose a second draft", e.detail
	case "buffer-other":
		return m.split.other.label(), "Focus the other SQL pane", e.detail
	case "buffer-unpin":
		return m.label(), "Close pane and keep draft", e.detail
	case "buffer-left", "buffer-right":
		return "SQL panes", e.title, e.detail
	case "column-profile":
		return grid, "Summarize loaded values", ""
	case "sparkline":
		return grid, "Toggle loaded data chart", ""
	case "sparkline-order":
		return grid, "Set chart order column", ""
	case "record", "record-close", "record-field":
		return grid, e.title, e.detail
	case "inspect-cell":
		return grid, "Inspect loaded cell locally", e.detail
	case "json":
		return grid, "Show JSON in selected cell", e.detail
	case "explorer", "zoom", "reset":
		return "Tab layout", e.title, e.detail
	case "pane-layouts":
		return "Pane layouts", "Manage pane presets", ""
	}
	return "", "", ""
}

func (p actionPreview) heading(width int) string {
	var labels []string
	if p.production {
		labels = append(labels, lipgloss.NewStyle().Foreground(theme.Active.Error).Bold(theme.Bold).Render("PROD"))
	}
	if p.readOnly {
		labels = append(labels, components.Title("READ ONLY"))
	}
	return components.Across(width, components.Title("Preview"), strings.Join(labels, "  "))
}

// Keep both the object and its owner visible, even at 32 columns.
func (p actionPreview) compact(width int) []string {
	target, scope := render.Cell(p.target), render.Cell(p.scope)
	room := width - 3
	left := min(ansi.StringWidth(target), max(room/2, room-ansi.StringWidth(scope)))
	context := ansi.Truncate(target, left, "…") + components.Muted(" · "+ansi.Truncate(scope, room-left, "…"))
	return []string{p.heading(width), context, components.Across(width, p.effect, components.Muted(p.shortcut))}
}

func (p actionPreview) side(width, height int) []string {
	lines := make([]string, height)
	lines[0] = p.heading(width)
	lines[2], lines[3] = components.Muted("Target"), ansi.Truncate(render.Cell(p.target), width, "…")
	lines[5], lines[6] = components.Muted("Scope"), ansi.Truncate(render.Cell(p.scope), width, "…")
	lines[8], lines[9] = components.Muted("On Enter"), p.effect
	if p.shortcut != "" {
		lines[height-1] = components.Across(width, components.Muted("Shortcut"), components.Title(p.shortcut))
	}
	return lines
}
