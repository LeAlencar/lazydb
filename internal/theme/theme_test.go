package theme

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
)

func TestCustomPalette(t *testing.T) {
	defer Configure(config.Appearance{})
	off := false
	if !Configure(config.Appearance{Theme: "terminal", Colors: map[string]string{"accent": "203", "bar": "#223344"}, Bold: &off, Italic: &off, Icons: &off}) {
		t.Fatal("explicit theme should disable detection")
	}
	if Active.Bg != nil || Active.Fg != nil || Active.Primary != lipgloss.Color("203") || Active.Bar != lipgloss.Color("#223344") || Bold || Italic || Symbol("›", ">") != ">" {
		t.Fatal("did not respect terminal colors or styles")
	}
	Toggle()
	if Active.Primary != lipgloss.Color("203") {
		t.Fatal("lost user accent on toggle")
	}
	if Configure(config.Appearance{Theme: "auto"}) || !Bold || !Italic || !Icons {
		t.Fatal("failed to restore defaults")
	}
}
func TestSurfaceRestoresColorAfterNestedStyle(t *testing.T) {
	s := Fill(lipgloss.NewStyle().Bold(true).Render("label")+" value", Active.Bar)
	if ansi.Strip(s) != "label value" || !strings.Contains(s, ansi.ResetStyle+ansi.NewStyle().ForegroundColor(Active.Fg).BackgroundColor(Active.Bar).String()+" value") {
		t.Fatalf("missing color after label: %q", s)
	}
}
