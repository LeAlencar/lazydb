package config

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
)

// Appearance is intentionally independent of connection credentials. Pointer
// booleans distinguish an explicit false from a missing preference.
type Appearance struct {
	Theme          string            `json:"theme,omitempty"`
	Colors         map[string]string `json:"colors,omitempty"`
	Bold           *bool             `json:"bold,omitempty"`
	Italic         *bool             `json:"italic,omitempty"`
	Icons          *bool             `json:"icons,omitempty"`
	Mouse          *bool             `json:"mouse,omitempty"`
	RelatedPreview *bool             `json:"related_preview,omitempty"`
	ReducedMotion  bool              `json:"reduced_motion,omitempty"`
	SidebarWidth   int               `json:"sidebar_width,omitempty"`
	Omarchy        bool              `json:"omarchy,omitempty"`
}

var hexColor = regexp.MustCompile(`^#[[:xdigit:]]{6}$`)

// ColorRoles lists the editable overrides in the theme editor's display order.
var ColorRoles = []string{
	"accent", "secondary", "background", "foreground", "sidebar", "bar",
	"selection", "muted", "error", "warning", "success", "border",
}

func IsColor(s string) bool {
	_, err := strconv.ParseUint(s, 10, 8)
	return err == nil || IsHexColor(s)
}

func (a Appearance) Validate() error {
	switch a.Theme {
	case "", "auto", "dark", "light", "terminal", "catppuccin", "tokyo-night", "gruvbox", "nord":
	default:
		return fmt.Errorf("appearance.theme must be auto, dark, light, terminal, catppuccin, tokyo-night, gruvbox or nord")
	}
	if a.SidebarWidth != 0 && (a.SidebarWidth < 16 || a.SidebarWidth > 80) {
		return fmt.Errorf("appearance.sidebar_width must be 0 (automatic) or 16–80")
	}
	for k, v := range a.Colors {
		if !slices.Contains(ColorRoles, k) {
			return fmt.Errorf("unknown appearance.colors key %q", k)
		}
		if !IsColor(v) {
			return fmt.Errorf("appearance.colors.%s must be #RRGGBB or an ANSI index from 0 to 255", k)
		}
	}
	return nil
}

// IsHexColor reports whether s is an RGB color in #RRGGBB form.
func IsHexColor(s string) bool { return hexColor.MatchString(s) }
