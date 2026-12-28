package theme

import (
	"image/color"
	"math"
)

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

// TextContrast reports the least legible text/surface pair. RGB values are
// unknown for native defaults and ANSI indexes, even on truecolor terminals.
type TextContrast struct {
	Text, Surface string
	Ratio         float64
	Partial       bool
}

func (t Theme) TextContrast() TextContrast {
	colors := t.Colors()
	var worst TextContrast
	for _, text := range []string{"foreground", "accent", "secondary", "success", "muted", "warning", "error"} {
		for _, surface := range []string{"background", "selection", "bar", "sidebar"} {
			fg, okFG := colors[text].(color.RGBA)
			bg, okBG := colors[surface].(color.RGBA)
			if !okFG || !okBG {
				worst.Partial = true
				continue
			}
			if ratio := contrast(fg, bg); worst.Ratio == 0 || ratio < worst.Ratio {
				worst.Ratio, worst.Text, worst.Surface = ratio, text, surface
			}
		}
	}
	return worst
}
