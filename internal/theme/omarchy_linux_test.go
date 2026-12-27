//go:build linux && !android

package theme

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/lealencar/lazydb/internal/config"
)

func omarchyPaths(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	configDir := filepath.Join(home, "custom-config")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", configDir)
	t.Cleanup(func() { Configure(config.Appearance{}) })
	const file = "omarchy/current/theme/colors.toml"
	return filepath.Join(home, ".local/state", file), filepath.Join(configDir, file)
}

func writeOmarchyPalette(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestOmarchyAppearance(t *testing.T) {
	path, _ := omarchyPaths(t)
	writeOmarchyPalette(t, path, `
# Active palette
mode = "light"
background = "#f0f0f0"
foreground = '#121212'
accent = "#223344" # primary
blue = "#445566"
cyan = "#004455"
red = "#991122"
color1 = "#ff0000"
green = "#114400"
yellow = "#775500"
dark_background = "#dfdfdf"
lighter_background = "#e7e7e7"
selection = "#aaccee"
dark_foreground = "#555555"
muted = "#888888"
hyprland_active_border = "rgba(798186ee) rgba(caccccee)"
`)
	if Configure(config.Appearance{}) || Active != darkTheme {
		t.Fatal("Omarchy must be opt-in")
	}
	var cfg config.Config
	if err := json.Unmarshal([]byte(`{"appearance_profiles":{"desktop":{"omarchy":true,"theme":"terminal","icons":false,"colors":{"success":"42","bar":"#c0c0c0"}}},"appearance_profile":"desktop"}`), &cfg); err != nil {
		t.Fatal(err)
	}
	a := cfg.SelectedAppearance()
	original := maps.Clone(a.Colors)
	before := Revision()
	if !Configure(a) || Icons || Revision() != before+1 {
		t.Fatal("expected a single manual palette change and plain icons")
	}
	want := Theme{
		Name: Light, Primary: lipgloss.Color("#223344"), Secondary: lipgloss.Color("#004455"),
		Bg: lipgloss.Color("#f0f0f0"), Fg: lipgloss.Color("#121212"),
		Error: lipgloss.Color("#991122"), Success: lipgloss.Color("42"), Warning: lipgloss.Color("#775500"),
		Sidebar: lipgloss.Color("#dfdfdf"), Bar: lipgloss.Color("#c0c0c0"), Selected: lipgloss.Color("#aaccee"),
		Muted: lipgloss.Color("#555555"), Border: lipgloss.Color("#888888"),
	}
	if Active != want || !maps.Equal(a.Colors, original) {
		t.Fatalf("palette = %+v, overrides = %v", Active, a.Colors)
	}
	Toggle()
	if Active.Name != Dark || Active.Bg != darkTheme.Bg || Active.Success != want.Success || Active.Bar != want.Bar {
		t.Fatalf("manual toggle should keep only explicit colors: %+v", Active)
	}
	writeOmarchyPalette(t, path, "background = '#0a0b0c'\nforeground = '#f0f1f2'\n")
	if !Configure(a) || Active.Name != Dark || Active.Bg != lipgloss.Color("#0a0b0c") || Active.Primary != darkTheme.Primary {
		t.Fatalf("profile was not reread: %+v", Active)
	}
	if !Configure(config.Appearance{Theme: "terminal"}) || Active != terminalTheme {
		t.Fatal("imported colors leaked into another appearance")
	}
}

func TestOmarchyLegacyAndPrecedence(t *testing.T) {
	path, legacy := omarchyPaths(t)
	writeOmarchyPalette(t, legacy, `
color0 = "#fefeff"
color7 = "#010203"
color4 = "#123456"
color1 = "#a00000"
selection_background = "#abcdef"
`)
	a := config.Appearance{Omarchy: true}
	if !Configure(a) || Active.Name != Light || Active.Primary != lipgloss.Color("#123456") ||
		Active.Error != lipgloss.Color("#a00000") || Active.Selected != lipgloss.Color("#abcdef") ||
		Active.Success != lightTheme.Success {
		t.Fatalf("legacy palette or light defaults missing: %+v", Active)
	}
	writeOmarchyPalette(t, path, "mode = 'dark'\nbg = '#010203'\nfg = '#dedede'\nselection = '#DEDEDE'\n")
	if !Configure(a) || Active.Name != Dark || Active.Fg != lipgloss.Color("#dedede") || Active.Selected != darkTheme.Selected {
		t.Fatalf("expected state directory to win: %+v", Active)
	}
	writeOmarchyPalette(t, path, "invalid")
	if Configure(a) || Active != darkTheme {
		t.Fatal("invalid current palette should restore auto detection, not a stale legacy theme")
	}
}

func TestOmarchyFallback(t *testing.T) {
	const base = "foreground = '#efefef'\nbackground = '#020202'\n"
	for name, data := range map[string]string{
		"missing":            "",
		"missing foreground": "background = '#aaaaaa'",
		"missing background": "foreground = '#bbbbbb'",
		"identical colors":   "foreground = '#aabbcc'\nbackground = '#AABBCC'",
		"empty color":        "background = ''\ncolor0 = '#020202'\ncolor7 = '#eeeeee'",
		"invalid mode":       base + "mode = 'other'",
		"invalid color":      base + "accent = '#ggg123'",
		"shell syntax":       base + `accent = "$(echo '#112233')"`,
		"control":            base + `red = "\u001b[31m"`,
		"numeric":            base + "cyan = '42'",
		"invalid TOML":       base + "red = 'unfinished",
		"duplicate":          base + "foreground = '#ff0000'",
		"oversized":          base + "#" + strings.Repeat("x", maxOmarchyBytes),
	} {
		t.Run(name, func(t *testing.T) {
			path, _ := omarchyPaths(t)
			if data != "" {
				writeOmarchyPalette(t, path, data)
			}
			a := config.Appearance{Omarchy: true, Theme: "terminal", Colors: map[string]string{"accent": "202"}}
			want := terminalTheme
			want.Primary = lipgloss.Color("202")
			if !Configure(a) || Active != want {
				t.Fatalf("expected terminal fallback with explicit accent: %+v", Active)
			}
		})
	}
}

func TestOmarchyOnlyReadsRegularFiles(t *testing.T) {
	path, legacy := omarchyPaths(t)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	if Configure(config.Appearance{Omarchy: true}) || Active != darkTheme {
		t.Fatal("unexpected palette from pipe")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	writeOmarchyPalette(t, legacy, "background = '#010203'\nforeground = '#dedede'\n")
	if err := os.Symlink(legacy, path); err != nil {
		t.Fatal(err)
	}
	if Configure(config.Appearance{Omarchy: true}) || Active != darkTheme {
		t.Fatal("followed a symlink or fell through to an older palette")
	}
}
