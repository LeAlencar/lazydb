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

func contrast(fg, bg color.Color) float64 {
	a, b := luminance(fg), luminance(bg)
	return (max(a, b) + 0.05) / (min(a, b) + 0.05)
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
