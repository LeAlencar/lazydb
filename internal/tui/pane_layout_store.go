package tui

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
)

const (
	maxPaneLayouts = 32
	maxPaneBytes   = 32 << 10
)

type paneLayoutFile struct {
	Version int          `json:"version"`
	Layouts []paneLayout `json:"layouts"`
}

// An empty client is a distinct local scope. Do not infer a client from a
// database, DSN, last active profile, or the client highlighted in a picker.
func (m Model) paneLayoutPath() (string, error) {
	if m.cfg.ValidateClients() != nil || m.pinned(m.workspace) {
		return "", errors.New("Reopen the profile to check its client.")
	}
	if !m.cfg.RememberPanes {
		return "", nil
	}
	path, err := config.Path()
	if err != nil {
		return "", errors.New("Cannot locate the configuration directory.")
	}
	return filepath.Join(filepath.Dir(path), "pane-layouts", layoutID(m.clientName)+".json"), nil
}

func validPaneName(name string) bool {
	width := ansi.StringWidth(name)
	return width > 0 && width <= 24 && len(name) <= 128 && strings.TrimSpace(name) == name && config.ValidateConnectionName(name) == nil
}

func validPaneLayouts(layouts []paneLayout) bool {
	if len(layouts) > maxPaneLayouts {
		return false
	}
	seen := make(map[string]bool)
	for _, p := range layouts {
		if !validPaneName(p.Name) || seen[p.Name] || p.Explorer <= 0 || p.Explorer >= 1 ||
			p.SQL <= 0 || p.SQL >= 1 || p.Split <= 0 || p.Split >= 1 ||
			!slices.Contains(paneEditorShares, p.EditorPercent) {
			return false
		}
		seen[p.Name] = true
	}
	return true
}

func (m Model) readPaneLayouts(path string) ([]paneLayout, error) {
	if path == "" {
		return m.paneLayouts[m.clientName], nil
	}
	file, err := readLayoutState[paneLayoutFile](path, maxPaneBytes)
	if err != nil || file == nil {
		return nil, err
	}
	if file.Version != 1 || len(file.Layouts) == 0 || !validPaneLayouts(file.Layouts) {
		return nil, errPrivateJSON
	}
	return file.Layouts, nil
}

func (m *Model) writePaneLayouts(previous, next []paneLayout) error {
	path, err := m.paneLayoutPath()
	if err != nil {
		return err
	}
	current, err := m.readPaneLayouts(path)
	if err != nil || !slices.Equal(previous, current) {
		return errors.New("Layouts changed. Reopen.")
	}
	if !validPaneLayouts(next) {
		return errors.New("Invalid layout or name.")
	}
	if path == "" {
		if m.paneLayouts == nil {
			m.paneLayouts = make(map[string][]paneLayout)
		}
		m.paneLayouts[m.clientName] = next
		return nil
	}
	// Respect a read-only directory even for a privileged process.
	denied := errors.New("Cannot save. Check access.")
	if runtime.GOOS != "windows" {
		for _, dir := range []string{filepath.Dir(path), filepath.Dir(filepath.Dir(path))} {
			if info, err := os.Stat(dir); err == nil && info.Mode().Perm()&0200 == 0 {
				return denied
			}
		}
	}
	var value any
	if len(next) > 0 {
		value = paneLayoutFile{Version: 1, Layouts: next}
	}
	if writePrivateJSON(path, value, maxPaneBytes) != nil {
		return denied
	}
	return nil
}
