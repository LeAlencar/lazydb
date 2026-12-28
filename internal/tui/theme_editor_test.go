package tui

import (
	"image/color"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/theme"
)

func themeFixture(t *testing.T, cfg *config.Config) *Model {
	t.Helper()
	dir := t.TempDir()
	for _, key := range []string{"HOME", "APPDATA", "USERPROFILE", "XDG_CONFIG_HOME"} {
		t.Setenv(key, dir)
	}
	t.Setenv("LAZYDB_REDUCE_MOTION", "1")
	t.Setenv("LAZYDB_MOUSE", "0")
	t.Cleanup(func() { theme.Configure(config.Appearance{}) })
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	m := NewWithDSN(cfg, "unused")
	t.Cleanup(func() { m.Close() })
	step(&m, tea.WindowSizeMsg{Width: 80, Height: 24})
	return &m
}

func editTheme(t *testing.T, m *Model) {
	t.Helper()
	step(m, controlKey('k'))
	typeText(m, "edit theme")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.themeEditor == nil || m.picker != nil {
		t.Fatal("palette did not open the theme editor")
	}
}

func TestThemeEditorCancelAndReset(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	cfg := &config.Config{Appearance: config.Appearance{Theme: "terminal", Icons: new(false), Bold: new(false), Colors: map[string]string{"accent": "42"}}}
	m := themeFixture(t, cfg)
	typeText(m, ":SELECT 'private draft'")
	step(m, controlKey('k'))
	typeText(m, "appearance nord")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	original, revision := theme.Active, theme.Revision()
	editTheme(t, m)
	checkCues(t, m, panelQuery, "Edit theme", "> Palette", "nord", "PROD", "SELECT", "-- muted", "> city", "> 7", "! Error", "Contrast depends on terminal", "r reset", "ctrl+s save", "esc cancel")
	if m.previewTheme() != original || original.Name != "nord" || strings.Contains(m.View().Content, "private") {
		t.Fatal("preview did not isolate the active session palette")
	}
	typeText(m, "ljd") // auto, accent, remove override
	if m.previewTheme().Primary != theme.Palette(theme.Dark).Primary || cfg.Appearance.Colors["accent"] != "42" {
		t.Fatal("clear must affect only the draft")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	typeText(m, "#101418")
	checkCues(t, m, panelQuery, "! Low 1.00", "background", "#101418_", "enter apply")
	if m.previewTheme().Primary != lipgloss.Color("#101418") || m.themeEditor.draft.Colors["accent"] != "" {
		t.Fatal("valid input should repaint before Enter without committing")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	typeText(m, "Gkkklr") // change bold, then reset all edits
	if m.previewTheme() != original || !reflect.DeepEqual(m.themeEditor.draft, m.themeEditor.original) {
		t.Fatal("reset did not return to opening values")
	}
	typeText(m, "gjdGkl")
	step(m, tea.KeyPressMsg{Code: tea.KeyF5})
	step(m, tea.MouseClickMsg{Button: tea.MouseLeft})
	step(m, tea.PasteMsg{Content: "ignored"})
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.themeEditor != nil || theme.Active != original || theme.Revision() != revision || theme.Bold || theme.Icons || !m.manualTheme {
		t.Fatal("cancel changed session theme or styles")
	}
	saved, err := config.Load()
	if err != nil || !reflect.DeepEqual(saved, cfg) || cfg.Appearance.Theme != "terminal" || cfg.Appearance.Colors["accent"] != "42" ||
		m.activePanel != panelQuery || m.queryeditor.SQL() != "SELECT 'private draft'" || m.queryeditor.Running() {
		t.Fatal("cancel changed settings, editor focus or SQL")
	}
}

func TestThemeEditorRejectsInvalidColors(t *testing.T) {
	m := themeFixture(t, &config.Config{})
	editTheme(t, m)
	typeText(m, "j")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	for _, s := range []string{"#fff", "256", "-1", "#zzzzzz", "42\n", "#badbad9", "\x1b[0m"} {
		step(m, controlKey('u'))
		step(m, tea.PasteMsg{Content: s})
		step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
		step(m, controlKey('s'))
		if m.themeEditor == nil || !m.themeEditor.editing || m.previewTheme() != theme.Active ||
			!strings.Contains(checkFrame(t, m, 32, 12), "Use #RRGGBB or ANSI 0-255") {
			t.Fatalf("accepted invalid color %q", s)
		}
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.themeEditor == nil || m.themeEditor.editing || len(m.themeEditor.draft.Colors) != 0 {
		t.Fatal("Esc should discard only the field")
	}
}

func TestThemeEditorSaveProfileAndReload(t *testing.T) {
	cfg := &config.Config{
		Appearance:        config.Appearance{Theme: "light"},
		AppearanceProfile: "other",
		AppearanceProfiles: map[string]config.Appearance{
			"office": {Theme: "dark", SidebarWidth: 26, RelatedPreview: new(false), Mouse: new(false), Colors: map[string]string{"bar": "0"}},
			"other":  {Theme: "nord"},
		},
		Keybindings: map[string]string{"theme": "z"}, Connections: []config.Connection{{Name: "demo", Env: "THEME_SAMPLE"}}, ActiveConnIndex: -1,
	}
	m := themeFixture(t, cfg)
	cfg.ActiveConnIndex = 0 // transient --conn selection
	step(m, controlKey('k'))
	typeText(m, "appearance office")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	editTheme(t, m)
	if !strings.Contains(checkFrame(t, m, 32, 12), "office") || m.previewTheme() != theme.Active {
		t.Fatal("incorrect session profile")
	}
	typeText(m, "llj") // terminal
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	step(m, tea.PasteMsg{Content: "255"})
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	typeText(m, "j")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	typeText(m, "#FeDd99")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	typeText(m, "Glklklkl") // motion, icons, italic, bold
	checkFrame(t, m, 80, 24)
	want, err := config.Load()
	if err != nil || want.AppearanceProfiles["office"].Theme != "dark" {
		t.Fatal("draft saved before Ctrl+S")
	}
	want.History = true // unrelated change on disk
	if err := config.Save(want); err != nil {
		t.Fatal(err)
	}
	path, _ := config.Path()
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	step(m, controlKey('s'))
	after, err := os.Stat(path)
	if err != nil || os.SameFile(before, after) || runtime.GOOS != "windows" && after.Mode().Perm()&0077 != 0 {
		t.Fatal("expected a private atomic replacement")
	}
	a := want.AppearanceProfiles["office"]
	a.Theme = "terminal"
	a.Colors["accent"], a.Colors["secondary"] = "255", "#FeDd99"
	a.ReducedMotion, a.Icons, a.Italic, a.Bold = true, new(false), new(false), new(false)
	want.AppearanceProfiles["office"] = a
	saved, err := config.Load()
	if err != nil || !reflect.DeepEqual(saved, want) || !reflect.DeepEqual(cfg.AppearanceProfiles["office"], a) || cfg.ActiveConnIndex != 0 || m.themeEditor != nil {
		t.Fatalf("save changed unrelated settings or targeted wrong profile: %+v", saved)
	}
	if theme.Active.Primary != lipgloss.Color("255") || theme.Active.Secondary != lipgloss.Color("#FeDd99") || theme.Active.Bg != nil || theme.Active.Fg != nil ||
		theme.Bold || theme.Italic || theme.Icons || m.mouseEnabled || m.relatedPreview || m.leftWidth() != 26 {
		t.Fatal("save did not take effect in the current session")
	}
	saved.AppearanceProfile = "office"
	reloaded := NewWithDSN(saved, "unused")
	defer reloaded.Close()
	if theme.Active.Name != theme.Terminal || theme.Active.Primary != lipgloss.Color("255") || theme.Bold || theme.Italic || theme.Icons {
		t.Fatal("reloaded appearance does not match saved appearance")
	}
}

func TestThemeEditorAutoAndStaleSave(t *testing.T) {
	m := themeFixture(t, &config.Config{Appearance: config.Appearance{Theme: "auto"}})
	step(m, tea.BackgroundColorMsg{Color: color.White})
	editTheme(t, m)
	if m.previewTheme().Name != theme.Light {
		t.Fatal("lost automatic light mode")
	}
	typeText(m, "Gkl")
	step(m, controlKey('s'))
	if m.manualTheme || theme.Active.Name != theme.Light || theme.Icons || m.cfg.Appearance.Theme != "auto" || !m.reducedMotion || m.mouseEnabled {
		t.Fatal("lost detection, style or environment settings")
	}
	step(m, tea.BackgroundColorMsg{Color: color.Black})
	editTheme(t, m)
	typeText(m, "hh")
	before := theme.Active
	if err := config.Save(&config.Config{Appearance: config.Appearance{Theme: "terminal"}}); err != nil {
		t.Fatal(err)
	}
	step(m, controlKey('s'))
	saved, err := config.Load()
	if err != nil || saved.Appearance.Theme != "terminal" || theme.Active != before || m.cfg.Appearance.Theme != "auto" || !strings.Contains(ansi.Strip(m.View().Content), "Appearance changed") {
		t.Fatal("stale editor overwrote changes or applied failed save")
	}
}

func TestThemeEditorExternalPalette(t *testing.T) {
	cfg := &config.Config{Appearance: config.Appearance{Omarchy: true, Theme: "terminal", Colors: map[string]string{"accent": "7"}}}
	m := themeFixture(t, cfg)
	// The isolated home has no external palette yet. Keep the fallback
	// transparent, and use an isolated desktop palette where supported.
	if theme.Active.Bg != nil {
		t.Fatal("unexpected background")
	}
	path := filepath.Join(os.Getenv("HOME"), ".local", "state", "omarchy", "current", "theme", "colors.toml")
	const palette = "background='#121212'\nforeground='#eeeeee'\naccent='#74c1dc'\n"
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(palette), 0600); err != nil {
		t.Fatal(err)
	}
	m.useAppearance(cfg.Appearance)
	editTheme(t, m)
	if m.previewTheme() != theme.Active || !strings.Contains(checkFrame(t, m, 32, 12), "Omarchy") {
		t.Fatal("wrong external source")
	}
	typeText(m, "jd")
	if runtime.GOOS == "linux" && m.previewTheme().Primary != lipgloss.Color("#74c1dc") {
		t.Fatal("clearing override failed to restore external accent")
	}
	typeText(m, "Gkl")
	step(m, controlKey('s'))
	saved, err := config.Load()
	if err != nil || !saved.Appearance.Omarchy || saved.Appearance.Theme != "terminal" || theme.Icons || len(saved.Appearance.Colors) > 0 {
		t.Fatal("external settings lost")
	}
	editTheme(t, m)
	typeText(m, "h")
	step(m, controlKey('s'))
	if !strings.Contains(checkFrame(t, m, 32, 12), "Replace Omarchy") || !cfg.Appearance.Omarchy {
		t.Fatal("missing replacement confirmation")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	step(m, controlKey('s'))
	step(m, controlKey('y'))
	saved, err = config.Load()
	if err != nil || saved.Appearance.Omarchy || saved.Appearance.Theme != "nord" || theme.Active.Name != "nord" {
		t.Fatal("explicit replacement failed")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != palette {
		t.Fatal("changed external palette")
	}
}

func TestThemeEditorSaveFailureKeepsDraft(t *testing.T) {
	m := themeFixture(t, &config.Config{Appearance: config.Appearance{Theme: "dark"}})
	editTheme(t, m)
	typeText(m, "l")
	// Save refuses malformed references without ever contacting a provider.
	path, _ := config.Path()
	const invalid = `{"appearance":{"theme":"dark"},"connections":[{"name":"sample","keyring":"invalid"}]}`
	if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	step(m, controlKey('s'))
	data, err := os.ReadFile(path)
	if err != nil || string(data) != invalid || m.cfg.Appearance.Theme != "dark" || theme.Active.Name != theme.Dark ||
		m.themeEditor == nil || m.previewTheme().Name != theme.Light || !strings.Contains(checkFrame(t, m, 32, 12), "Save failed") {
		t.Fatal("failed save must keep the file, active theme and editable draft intact")
	}
}
