package theme

import (
	"image/color"
	"math"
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

// Relative luminance of opaque sRGB colors, per WCAG 2.2.
func luminance(c color.Color) float64 {
	linear := func(v uint32) float64 {
		x := float64(v) / 65535
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	r, g, b, _ := c.RGBA()
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}

func TestPresetContrast(t *testing.T) {
	for _, p := range Presets {
		t.Run(p.Label, func(t *testing.T) {
			surfaces := map[string]color.Color{"canvas": p.Bg, "selected": p.Selected, "bar": p.Bar, "sidebar": p.Sidebar}
			text := map[string]color.Color{
				"text": p.Fg, "keywords": p.Primary, "functions": p.Secondary, "strings": p.Success,
				"comments and NULL": p.Muted, "warnings and numbers": p.Warning, "PROD and errors": p.Error,
			}
			for surface, bg := range surfaces {
				for role, fg := range text {
					if ratio := (luminance(fg) + 0.05) / (luminance(bg) + 0.05); ratio < 4.5 {
						t.Errorf("%s on %s has contrast %.3f, want at least 4.5", role, surface, ratio)
					}
				}
			}
			if p.Selected == p.Bg || p.Selected == p.Sidebar || p.Selected == p.Bar {
				t.Error("selection blends into its background")
			}
		})
	}
}
