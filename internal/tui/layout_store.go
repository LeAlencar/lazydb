package tui

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/lealencar/lazydb/internal/render"
)

const (
	layoutVersion    = 1
	maxLayoutBytes   = 512 << 10
	maxLayoutColumns = 4096
)

// Each table has its own atomic snapshot. Concurrent tabs can change
// different tables without rewriting a shared preferences file.
type layoutStore struct{ path string }

type savedLayout struct {
	Version int           `json:"version"`
	Columns []savedColumn `json:"columns"`
}

type savedColumn struct {
	ID     string `json:"id"`
	Width  int    `json:"width,omitempty"`
	Hidden bool   `json:"hidden,omitempty"`
	Pinned bool   `json:"pinned,omitempty"`
}

func layoutID(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func newLayoutStore(configPath, target, catalog, schema, table string) layoutStore {
	key := layoutID(target + "\x00" + catalog + "\x00" + schema + "\x00" + table)
	return layoutStore{filepath.Join(filepath.Dir(configPath), "layouts", key+".json")}
}

func (s layoutStore) columnID(name string) string {
	return layoutID(filepath.Base(s.path) + "\x00" + name)
}

func readLayoutState[T any](path string, limit int) (*T, error) {
	dir, err := os.Lstat(filepath.Dir(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !dir.IsDir() || runtime.GOOS != "windows" && dir.Mode().Perm()&0077 != 0 {
		return nil, errPrivateJSON
	}
	return readPrivateJSON[T](path, limit)
}

func (s layoutStore) read() (*savedLayout, error) {
	layout, err := readLayoutState[savedLayout](s.path, maxLayoutBytes)
	if err != nil || layout == nil {
		return nil, err
	}
	if layout.Version != layoutVersion || len(layout.Columns) == 0 || len(layout.Columns) > maxLayoutColumns {
		return nil, errPrivateJSON
	}
	seen := make(map[string]bool, len(layout.Columns))
	pinned := false
	for _, c := range layout.Columns {
		if id, err := hex.DecodeString(c.ID); err != nil || len(id) != sha256.Size || seen[c.ID] || c.Pinned && pinned {
			return nil, errPrivateJSON
		}
		seen[c.ID], pinned = true, pinned || c.Pinned
	}
	return layout, nil
}

// Never serialize grids or bookmarks. Only the explicit sizing overrides,
// flags and ordered fingerprints of the original column names belong here.
func (s layoutStore) snapshot(names []string, order []render.Column, pin int) (*savedLayout, error) {
	if len(names) == 0 || len(names) > maxLayoutColumns || len(order) != len(names) {
		return nil, errPrivateJSON
	}
	layout := &savedLayout{Version: layoutVersion, Columns: make([]savedColumn, len(names))}
	seen := make(map[string]bool, len(names))
	for i, c := range order {
		if c.Index < 0 || c.Index >= len(names) {
			return nil, errPrivateJSON
		}
		name := names[c.Index]
		if name == "" || seen[name] {
			return nil, errPrivateJSON
		}
		seen[name] = true
		layout.Columns[i] = savedColumn{ID: s.columnID(name), Width: c.Width, Hidden: c.Hidden, Pinned: c.Index == pin}
	}
	return layout, nil
}

func (s layoutStore) write(layout *savedLayout) error {
	// Preserve unreadable files and formats written by a newer version.
	if _, err := s.read(); err != nil {
		return err
	}
	if layout == nil {
		return writePrivateJSON(s.path, nil, maxLayoutBytes)
	}
	return writePrivateJSON(s.path, layout, maxLayoutBytes)
}

// Match exact identifiers only. Keep surviving fields in the user's order,
// then append additions in catalog order, visible and automatically sized.
func (s layoutStore) match(layout *savedLayout, names []string) ([]render.Column, int) {
	if len(names) == 0 || len(names) > maxLayoutColumns {
		return nil, -1
	}
	positions := make(map[string]int, len(names))
	for i, name := range names {
		id := s.columnID(name)
		if _, duplicate := positions[id]; duplicate || name == "" {
			return nil, -1
		}
		positions[id] = i
	}
	order := make([]render.Column, 0, len(names))
	pin, visible := -1, false
	for _, c := range layout.Columns {
		i, ok := positions[c.ID]
		if !ok {
			continue
		}
		delete(positions, c.ID)
		order = append(order, render.Column{Index: i, Width: c.Width, Hidden: c.Hidden})
		if c.Pinned {
			pin = i
		}
		visible = visible || !c.Hidden
	}
	if len(positions) == 0 && !visible {
		order[0].Hidden = false
	}
	if len(positions) > 0 {
		for i, name := range names {
			if _, added := positions[s.columnID(name)]; added {
				order = append(order, render.Column{Index: i})
			}
		}
	}
	return order, pin
}
