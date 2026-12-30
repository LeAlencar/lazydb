package tui

import (
	"path/filepath"
	"slices"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

const (
	recentCommands   = 5
	paletteFileLimit = 16 << 10
)

// This allowlist is also the on-disk vocabulary. A new action must have a
// stable, public ID before it can participate. Never derive IDs from labels,
// shortcuts, arbitrary values, object names, tab numbers or editor state.
func knownCommand(id string) bool {
	switch id {
	case "home", "client-list", "client-manage", "sql", "new", "connect", "reconnect",
		"explorer", "zoom", "reset", "theme", "edit-theme", "help", "vim", "appearance",
		"buffer-new", "buffer-open", "buffer-switch", "buffer-save", "buffer-save-as", "buffer-close",
		"buffer-split", "buffer-other", "buffer-unpin", "buffer-left", "buffer-right",
		"global", "catalog", "reports", "report-center", "report-editor", "external-editor",
		"history", "bookmarks", "save-bookmark", "complete", "expand-selection", "shrink-selection",
		"next-occurrence", "clear-cursors", "plan", "statement", "format", "columns",
		"column-profile", "sample-overview", "sparkline", "record-field", "record", "record-close",
		"json", "result-sql", "compare-results", "trail", "edit", "pin", "reset-layout",
		"sort", "preview", "filter", "match", "children", "follow", "relationships", "diagram",
		"filters", "clear", "refresh", "favorites", "star", "refresh-catalog",
		"view-data", "view-columns", "view-indexes", "view-links",
		"page-csv", "page-json", "page-markdown", "page-html",
		"results-csv", "results-json", "results-markdown", "results-html":
		return true
	}
	for _, preset := range theme.Presets {
		if id == "preset-"+string(preset.Name) {
			return true
		}
	}
	return false
}

func (e paletteEntry) commandID() string {
	id := e.action
	switch id {
	case "view":
		views := [...]string{"view-data", "view-columns", "view-indexes", "view-links"}
		if e.tab < 0 || e.tab >= len(views) {
			return ""
		}
		return views[e.tab]
	case "page", "results", "preset":
		id += "-" + e.value
	case "appearance":
		if e.value != "" {
			return "" // user-defined profile
		}
	}
	if knownCommand(id) {
		return id
	}
	return ""
}

type paletteOrder struct {
	Pins   []string `json:"pins,omitempty"`
	Recent []string `json:"recent,omitempty"`
}

type palettePreferences struct {
	paletteOrder
	dirty, unavailable bool
}

func paletteFile() (string, error) {
	path, err := config.Path()
	return filepath.Join(filepath.Dir(path), "palette.json"), err
}

func loadPalettePreferences() palettePreferences {
	path, err := paletteFile()
	if err != nil {
		return palettePreferences{unavailable: true}
	}
	saved, err := readPrivateJSON[paletteOrder](path, paletteFileLimit)
	if err != nil || saved == nil {
		return palettePreferences{unavailable: err != nil}
	}
	var p palettePreferences
	seen := make(map[string]bool)
	add := func(dest *[]string, id string) {
		if !seen[id] && knownCommand(id) {
			*dest = append(*dest, id)
			seen[id] = true
		}
	}
	for _, id := range saved.Pins {
		add(&p.Pins, id)
	}
	for _, id := range saved.Recent {
		if len(p.Recent) == recentCommands {
			break
		}
		add(&p.Recent, id)
	}
	return p
}

// SavePalette runs on clean exit only. Keep file access out of key handling.
func (m Model) SavePalette() error {
	p := m.palette
	if !m.cfg.RememberPalette || !p.dirty {
		return nil
	}
	if p.unavailable {
		return errPrivateJSON
	}
	path, err := paletteFile()
	if err != nil {
		return err
	}
	if len(p.Pins)+len(p.Recent) == 0 {
		return writePrivateJSON(path, nil, paletteFileLimit)
	}
	return writePrivateJSON(path, p.paletteOrder, paletteFileLimit)
}

func (p *palettePreferences) remember(e paletteEntry) {
	id := e.commandID()
	if id == "" || slices.Contains(p.Pins, id) {
		return
	}
	p.Recent = slices.Insert(removeCommand(p.Recent, id), 0, id)
	p.Recent = p.Recent[:min(len(p.Recent), recentCommands)]
	p.dirty = true
}

func removeCommand(ids []string, id string) []string {
	if i := slices.Index(ids, id); i >= 0 {
		return slices.Delete(ids, i, i+1)
	}
	return ids
}

func (m *Model) paletteKey(key string) {
	p := &m.palette
	if key == "ctrl+r" {
		p.paletteOrder = paletteOrder{}
		m.picker = &switcher{row: m.current}
	} else {
		rows := m.matches()
		if m.picker.row >= len(rows) {
			return
		}
		id := rows[m.picker.row].commandID()
		if id == "" {
			return
		}
		if slices.Contains(p.Pins, id) {
			p.Pins = removeCommand(p.Pins, id)
		} else {
			p.Pins = append(p.Pins, id)
			p.Recent = removeCommand(p.Recent, id)
		}
		m.invalidateCommands()
	}
	p.dirty = true
}

// Sort only the existing commands. Actions missing from this workspace never
// acquire a row, a preview or a fallback handler from the saved preferences.
func (p paletteOrder) position(e paletteEntry) int {
	if len(p.Pins)+len(p.Recent) == 0 {
		return 0
	}
	id := e.commandID()
	if i := slices.Index(p.Pins, id); i >= 0 {
		return i + 1
	}
	if i := slices.Index(p.Recent, id); i >= 0 {
		return len(p.Pins) + i + 1
	}
	return 0
}

func (m Model) paletteHeading(width int, entries []paletteEntry) string {
	hint := "^P pin"
	if m.picker.row < len(entries) {
		e := entries[m.picker.row]
		switch {
		case e.commandID() == "":
			hint = "^R reset"
		case e.position > 0 && e.position <= len(m.palette.Pins):
			hint = "^P unpin"
		}
	}
	if width >= 56 {
		if hint == "^R reset" {
			hint = "^P pin"
		}
		hint = "P pinned  R recent   " + hint + "  ^R reset"
	}
	return components.Across(width, "Command palette", hint)
}
