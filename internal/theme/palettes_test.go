package theme

import (
	"image/color"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/lealencar/lazydb/internal/config"
)

func TestPresetConfiguration(t *testing.T) {
	defer Configure(config.Appearance{})
	for name, background := range map[string]string{
		"catppuccin": "#1E1E2E", "tokyo-night": "#1A1B26", "gruvbox": "#282828", "nord": "#2E3440",
	} {
		a := config.Appearance{Theme: name}
		cfg := config.Config{Appearance: a, AppearanceProfile: "work", AppearanceProfiles: map[string]config.Appearance{"work": a}}
		if err := cfg.ValidatePreferences(); err != nil {
			t.Fatal(err)
		}
		if !Configure(cfg.SelectedAppearance()) || string(Active.Name) != name || Active.Bg != lipgloss.Color(background) || !Active.IsDark() {
			t.Fatalf("incorrect preset for %s: %+v", name, Active)
		}
		base := Active
		a.Colors = map[string]string{"accent": "203", "selection": "#223344"}
		Configure(a)
		if Active.Primary != lipgloss.Color("203") || Active.Selected != lipgloss.Color("#223344") || Active.Fg != base.Fg {
			t.Fatalf("%s lost overrides or inherited text color", name)
		}
		if Toggle() != Light || Active.Primary != lipgloss.Color("203") {
			t.Fatalf("%s did not toggle to light with overrides", name)
		}
		Configure(config.Appearance{Theme: name})
		if Active != base {
			t.Fatalf("overrides mutated %s", name)
		}
	}
}

func TestBuiltinContrast(t *testing.T) {
	// Only opaque RGB palettes have known luminances. Terminal colors
	// are indexes into the user's palette, even on a truecolor terminal.
	palettes := []Theme{darkTheme, lightTheme}
	for _, preset := range Presets {
		palettes = append(palettes, preset.Theme)
	}
	for _, p := range palettes {
		t.Run(string(p.Name), func(t *testing.T) {
			type role struct {
				name  string
				color color.Color
			}
			surfaces := []role{{"canvas", p.Bg}, {"selected", p.Selected}, {"bar", p.Bar}, {"sidebar", p.Sidebar}}
			text := []role{
				{"text", p.Fg}, {"accent", p.Primary}, {"secondary", p.Secondary},
				{"success", p.Success}, {"muted", p.Muted}, {"warning", p.Warning}, {"error", p.Error},
			}
			for _, fg := range text {
				for _, bg := range surfaces {
					ratio := contrast(fg.color, bg.color)
					t.Logf("%s on %s %.2f:1", fg.name, bg.name, ratio)
					if ratio < 4.5 {
						t.Errorf("%s on %s has contrast %.3f, want at least 4.5", fg.name, bg.name, ratio)
					}
				}
			}
			t.Logf("selection on canvas %.2f:1, border on canvas %.2f:1", contrast(p.Selected, p.Bg), contrast(p.Border, p.Bg))
			if p.Selected == p.Bg || p.Selected == p.Sidebar || p.Selected == p.Bar {
				t.Error("selection blends into its background")
			}
		})
	}
}

func TestPreviewColorsAndContrast(t *testing.T) {
	base := Palette(Dark)
	for _, role := range config.ColorRoles {
		if c := base.WithColors(map[string]string{role: "#123456"}).Colors()[role]; c != lipgloss.Color("#123456") {
			t.Fatalf("cannot override %s", role)
		}
	}
	if c := base.TextContrast(); c.Partial || c.Ratio < 5.24 || c.Ratio > 5.26 || c.Text != "muted" || c.Surface != "selection" {
		t.Fatalf("unexpected minimum contrast %+v", c)
	}
	if c := Palette(Terminal).TextContrast(); !c.Partial || c.Ratio != 0 {
		t.Fatal("guessed native contrast")
	}
	mixed := base.WithColors(map[string]string{"error": "2", "muted": "255", "foreground": "#101418"})
	if c := mixed.TextContrast(); !c.Partial || c.Ratio != 1 || c.Text != "foreground" || c.Surface != "background" {
		t.Fatalf("ANSI colors hid a known low-contrast pair %+v", c)
	}
}
