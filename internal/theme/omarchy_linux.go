//go:build linux && !android

package theme

import (
	"errors"
	"image/color"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"charm.land/lipgloss/v2"
	"github.com/BurntSushi/toml"
	"github.com/lealencar/lazydb/internal/config"
)

const maxOmarchyBytes = 16 << 10

func omarchyTheme() (Theme, bool) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return Theme{}, false
	}
	// Older installations kept the active theme in the config directory.
	const palette = "omarchy/current/theme/colors.toml"
	// A replaced file (for example, a FIFO) must not stall TUI startup.
	const flags = os.O_RDONLY | syscall.O_NONBLOCK | syscall.O_NOCTTY | syscall.O_NOFOLLOW
	f, err := os.OpenFile(filepath.Join(home, ".local", "state", palette), flags, 0)
	if errors.Is(err, os.ErrNotExist) {
		dir, dirErr := os.UserConfigDir()
		if dirErr != nil {
			return Theme{}, false
		}
		f, err = os.OpenFile(filepath.Join(dir, palette), flags, 0)
	}
	if err != nil {
		return Theme{}, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxOmarchyBytes {
		return Theme{}, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxOmarchyBytes+1))
	if err != nil || len(data) > maxOmarchyBytes {
		return Theme{}, false
	}
	return parseOmarchy(data)
}

type omarchyPalette map[string]string

func (p omarchyPalette) first(keys ...string) (string, bool) {
	for _, key := range keys {
		if value, ok := p[key]; ok {
			return value, true
		}
	}
	return "", false
}

func parseOmarchy(data []byte) (Theme, bool) {
	var p omarchyPalette
	if err := toml.Unmarshal(data, &p); err != nil {
		return Theme{}, false
	}
	bg, _ := p.first("background", "bg", "color0")
	fg, _ := p.first("foreground", "fg", "color7")
	if !config.IsHexColor(bg) || !config.IsHexColor(fg) {
		return Theme{}, false
	}

	background, foreground := lipgloss.Color(bg), lipgloss.Color(fg)
	if background == foreground {
		return Theme{}, false
	}
	t := darkTheme
	mode, ok := p.first("mode", "theme_type")
	if !ok {
		// Match Omarchy's brightness test when no mode is specified.
		r, g, b, _ := background.RGBA()
		mode = "dark"
		if (r>>8)+(g>>8)+(b>>8) > 382 {
			mode = "light"
		}
	}
	if mode == "light" {
		t = lightTheme
	} else if mode != "dark" {
		return Theme{}, false
	}
	t.Bg, t.Fg = background, foreground
	defaultSelection := t.Selected

	// Prefer semantic colors over the older ANSI keys. Missing roles keep
	// their dark or light defaults. Reject a malformed palette as a unit.
	for _, role := range []struct {
		dst  *color.Color
		keys []string
	}{
		{&t.Primary, []string{"accent", "blue", "color4"}},
		{&t.Secondary, []string{"cyan", "color6"}},
		{&t.Error, []string{"red", "color1"}},
		{&t.Success, []string{"green", "color2"}},
		{&t.Warning, []string{"yellow", "color3"}},
		{&t.Sidebar, []string{"dark_background", "dark_bg"}},
		{&t.Bar, []string{"lighter_background", "lighter_bg"}},
		{&t.Selected, []string{"selection", "selection_background"}},
		{&t.Muted, []string{"dark_foreground", "dark_fg", "muted", "color8"}},
		{&t.Border, []string{"muted", "color8"}},
	} {
		v, ok := p.first(role.keys...)
		if !ok {
			continue
		}
		if !config.IsHexColor(v) {
			return Theme{}, false
		}
		*role.dst = lipgloss.Color(v)
	}
	// Some terminal palettes invert the text on selection. lazydb keeps
	// the original foreground and accent when highlighting a row.
	if t.Selected == t.Fg || t.Selected == t.Primary {
		t.Selected = defaultSelection
	}
	return t, true
}
