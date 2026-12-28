package tui

import (
	"maps"
	"reflect"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/theme"
)

var themeSettings = slices.Concat([]string{"Palette"}, config.ColorRoles, []string{"Bold", "Italic", "Icons", "Reduce motion"})

type themeEditor struct {
	original, draft  config.Appearance
	palettes         []string
	row              int
	editing, confirm bool
	input, problem   string
}

func (m *Model) openThemeEditor() {
	a := m.cfg.AppearanceFor(m.appearanceProfile)
	if m.sessionPalette != "" {
		a.Theme, a.Omarchy = string(m.sessionPalette), false
	}
	p := &themeEditor{original: a, palettes: []string{"auto", "dark", "light", "terminal"}}
	for _, preset := range theme.Presets {
		p.palettes = append(p.palettes, string(preset.Name))
	}
	if a.Omarchy {
		p.palettes = append(p.palettes, "Omarchy")
	}
	p.reset()
	m.themeEditor = p
}

func (p *themeEditor) reset() {
	p.draft = p.original
	p.draft.Colors = maps.Clone(p.original.Colors)
}

func (p *themeEditor) source() string {
	if p.draft.Omarchy {
		return "Omarchy"
	}
	if p.draft.Theme == "" {
		return "auto"
	}
	return p.draft.Theme
}

func (p *themeEditor) cycle(delta int) {
	i := slices.Index(p.palettes, p.source())
	name := p.palettes[(i+delta+len(p.palettes))%len(p.palettes)]
	p.draft.Omarchy = name == "Omarchy"
	if p.draft.Omarchy || name == "auto" && p.original.Theme == "" {
		name = p.original.Theme
	}
	p.draft.Theme = name
}

func themeStyleEnabled(setting *bool) bool { return setting == nil || *setting }

func (p *themeEditor) change(delta int) {
	a := &p.draft
	switch themeSettings[p.row] {
	case "Palette":
		p.cycle(delta)
	case "Bold":
		a.Bold = new(!themeStyleEnabled(a.Bold))
	case "Italic":
		a.Italic = new(!themeStyleEnabled(a.Italic))
	case "Icons":
		a.Icons = new(!themeStyleEnabled(a.Icons))
	case "Reduce motion":
		a.ReducedMotion = !a.ReducedMotion
	default:
		p.editing, p.input = true, ""
	}
}

// Keep incomplete or invalid input out of both the draft and Lip Gloss.
// Reject an entire oversized paste, even if its prefix is a valid color.
func (p *themeEditor) typeColor(s string) {
	if len(p.input)+len(s) > 7 || strings.IndexFunc(s, func(r rune) bool { return r < '!' || r > '~' }) >= 0 {
		p.input, p.problem = "", "Use #RRGGBB or ANSI 0-255"
		return
	}
	p.input += s
	p.problem = ""
}

func (p *themeEditor) editColor(k tea.KeyPressMsg) {
	switch k.String() {
	case "esc":
		p.editing, p.problem = false, ""
	case "ctrl+u":
		p.input, p.problem = "", ""
	case "backspace":
		p.input, p.problem = p.input[:max(0, len(p.input)-1)], ""
	case "enter":
		if !config.IsColor(p.input) {
			p.problem = "Use #RRGGBB or ANSI 0-255"
			return
		}
		if p.draft.Colors == nil {
			p.draft.Colors = make(map[string]string)
		}
		p.draft.Colors[themeSettings[p.row]] = p.input
		p.editing, p.problem = false, ""
	default:
		if k.Text != "" {
			p.typeColor(k.Text)
		}
	}
}

func (m *Model) themeEditorInput(msg tea.Msg) tea.Cmd {
	p := m.themeEditor
	if paste, ok := msg.(tea.PasteMsg); ok && p.editing {
		p.typeColor(paste.Content)
	}
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return nil
	}
	key := k.String()
	if key == "ctrl+c" {
		return tea.Quit
	}
	if p.editing {
		p.editColor(k)
		return nil
	}
	if p.confirm {
		p.confirm = false
		if key == "ctrl+y" {
			return m.saveTheme()
		}
		return nil
	}
	p.problem = ""
	switch key {
	case "esc":
		m.themeEditor = nil
	case "up", "k", "shift+tab":
		p.row = max(0, p.row-1)
	case "down", "j", "tab":
		p.row = min(len(themeSettings)-1, p.row+1)
	case "home", "g":
		p.row = 0
	case "end", "G":
		p.row = len(themeSettings) - 1
	case "left", "h":
		p.change(-1)
	case "right", "l", "enter", "space":
		p.change(1)
	case "d", "delete":
		delete(p.draft.Colors, themeSettings[p.row])
	case "r":
		p.reset()
	case "ctrl+s":
		if m.cfg.AppearanceFor(m.appearanceProfile).Omarchy && !p.draft.Omarchy {
			p.confirm = true
			return nil
		}
		return m.saveTheme()
	}
	return nil
}

// Merge only this appearance into a fresh config. In particular, --conn may
// have changed the in-memory index and another process may have saved options.
func (m *Model) saveTheme() tea.Cmd {
	p, profile := m.themeEditor, m.appearanceProfile
	next, err := config.Load()
	if err != nil {
		p.problem = "Cannot read config.json"
		return nil
	}
	_, exists := next.AppearanceProfiles[profile]
	if profile != "" && !exists || !reflect.DeepEqual(next.AppearanceFor(profile), m.cfg.AppearanceFor(profile)) {
		p.problem = "Appearance changed. Restart"
		return nil
	}
	a := p.draft
	if len(a.Colors) == 0 {
		a.Colors = nil
	}
	if profile == "" {
		next.Appearance = a
	} else {
		next.AppearanceProfiles[profile] = a
	}
	if next.ValidatePreferences() != nil || config.Save(next) != nil {
		p.problem = "Save failed. Check config.json"
		return nil
	}
	if profile == "" {
		m.cfg.Appearance = a
	} else {
		m.cfg.AppearanceProfiles[profile] = a
	}
	m.themeEditor = nil
	if m.running == 0 {
		m.statusbar.SetStatus("Theme saved")
	}
	return m.useAppearance(a)
}
