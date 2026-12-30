package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/theme"
)

type cellFrame struct {
	t *testing.T
	uv.ScreenBuffer
}

// Draw the original ANSI frame with Bubble Tea's cell decoder. Check dimensions
// first, since a fixed-size buffer would silently clip or pad a broken frame.
func drawCells(t *testing.T, size tea.WindowSizeMsg, content string, profile colorprofile.Profile) cellFrame {
	t.Helper()
	layoutRows(t, size, content)
	screen := uv.NewScreenBuffer(size.Width, size.Height)
	screen.Method = ansi.GraphemeWidth
	uv.NewStyledString(content).Draw(&screen, screen.Bounds())
	for _, line := range screen.Lines {
		for x, c := range line {
			line[x].Style = uv.ConvertStyle(c.Style, profile)
		}
	}
	return cellFrame{t, screen}
}

func describeCell(c uv.Cell) string {
	s := c.Style
	return fmt.Sprintf("%q width=%d fg=%s bg=%s bold=%t reverse=%t other=%#x underline=%d",
		c.Content, c.Width, colorLabel(s.Fg), colorLabel(s.Bg), s.Attrs&uv.AttrBold != 0,
		s.Attrs&uv.AttrReverse != 0, s.Attrs&^(uv.AttrBold|uv.AttrReverse), s.Underline)
}

// Coordinates are zero-based display columns and rows, including wide glyphs.
func (f cellFrame) span(x, y int, text string, style uv.Style) {
	f.t.Helper()
	g := uniseg.NewGraphemes(text)
	for g.Next() {
		want := uv.Cell{Content: g.Str(), Width: g.Width(), Style: style}
		got := f.CellAt(x, y)
		if got == nil {
			f.t.Fatalf("row %d column %d outside frame for %q", y+1, x+1, text)
		}
		if !got.Equal(&want) {
			f.t.Fatalf("row %d column %d in %q (see docs/layout-tests.md)\nwant %s\n got %s\nrow %q",
				y+1, x+1, text, describeCell(want), describeCell(*got), f.Line(y).String())
		}
		x += want.Width
	}
}

// The mask review must hide even single-cell fragments of the workspace.
func (f cellFrame) blankOutside(dialog uv.Rectangle) {
	f.t.Helper()
	for y, line := range f.Lines {
		for x, c := range line {
			if !uv.Pos(x, y).In(dialog) && c.Content != " " {
				f.t.Fatalf("mask backdrop exposed %q at row %d column %d", c.Content, y+1, x+1)
			}
		}
	}
}

// Grid origin, first digit of order 102, customer ID and SQL heading row.
type cellLayout struct {
	width, height           int
	left, id, customer, sql int
}

func TestTerminalCells(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"HOME", "APPDATA", "USERPROFILE", "XDG_CONFIG_HOME"} {
		t.Setenv(key, dir)
	}
	t.Cleanup(func() { theme.Configure(config.Appearance{}) })
	for _, tc := range []struct {
		name           string
		palette        theme.Name
		reduced, plain bool
	}{
		{"dark", theme.Dark, false, false},
		{"light-reduced", theme.Light, true, false},
		{"no-color-reduced", theme.Terminal, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := theme.Palette(tc.palette)
			profile, bold := colorprofile.TrueColor, uint8(uv.AttrBold)
			marker, edge, brand := "›", "─", " ▞ lazydb"
			a := config.Appearance{Theme: string(tc.palette), ReducedMotion: tc.reduced, RelatedPreview: new(false)}
			t.Setenv("TERM", "xterm-256color")
			t.Setenv("NO_COLOR", "")
			if tc.plain {
				t.Setenv("NO_COLOR", "1")
				// Model.View precedes Bubble Tea's NO_COLOR conversion.
				profile, bold = colorprofile.ASCII, 0
				marker, edge, brand = ">", "-", " lazydb"
				p = theme.Theme{}
				a.Icons, a.Bold, a.Italic = new(false), new(false), new(false)
			}
			m, _ := configuredApp(t, &config.Config{Appearance: a}, db.DemoDSN)
			// configuredApp forces reduced motion during synchronous startup.
			t.Setenv("LAZYDB_REDUCE_MOTION", "")
			m.useAppearance(a)
			m.statusbar.SetExecDuration(0)
			press := func(key rune) { step(m, tea.KeyPressMsg{Code: key}) }
			if tc.reduced {
				// Check before a resize could finish a pending animation.
				press('b')
				if m.animating || m.leftWidth() != 0 {
					t.Fatal("reduced motion did not hide the explorer immediately")
				}
				press('b')
				press(tea.KeyTab)
			}

			// Cross the explorer breakpoint in both directions on the same model.
			check := func(name string, focus panel, inspect func(cellFrame, cellLayout)) {
				t.Run(name, func(t *testing.T) {
					for _, l := range []cellLayout{
						{144, 44, 36, 50, 78, 20},
						{68, 24, 18, 22, 40, 11},
						{67, 24, 0, 9, 32, 11},
						{32, 12, 0, 3, 20, 1},
						{80, 24, 20, 27, 48, 11},
					} {
						size := tea.WindowSizeMsg{Width: l.width, Height: l.height}
						step(m, size)
						t.Run(fmt.Sprintf("%dx%d", l.width, l.height), func(t *testing.T) {
							if m.activePanel != focus || m.animating || m.reducedMotion != tc.reduced {
								t.Fatalf("panel=%d want %d, animating=%t reduced=%t", m.activePanel, focus, m.animating, m.reducedMotion)
							}
							inspect(drawCells(t, size, m.View().Content, profile), l)
						})
					}
				})
			}

			press(tea.KeyDown)
			press(tea.KeyRight)
			check("grid", panelMain, func(f cellFrame, l cellLayout) {
				f.span(l.left, 1, "[1 Data]", uv.Style{Fg: p.Primary, Bg: p.Bar, Attrs: bold | uv.AttrReverse})
				f.span(l.customer-12, 2, marker+" customer_id", uv.Style{Fg: p.Primary, Bg: p.Bg})
				f.span(l.left, 4, marker, uv.Style{Fg: p.Primary, Bg: p.Selected, Attrs: bold})
				f.span(l.id, 4, "102", uv.Style{Fg: p.Fg, Bg: p.Selected})
				f.span(l.customer, 4, "2", uv.Style{Fg: p.Primary, Bg: p.Selected, Attrs: bold | uv.AttrReverse})
				f.span(l.customer, 3, "1", uv.Style{Fg: p.Warning, Bg: p.Bg})
			})

			press(':')
			const selection = "東京 Cafe\u0301'"
			m.queryeditor.SetQuery("SELECT '" + selection)
			for range uniseg.GraphemeClusterCount(selection) {
				step(m, tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
			}
			editor := func(f cellFrame, l cellLayout) {
				if l.sql > 1 {
					f.span(l.left, 1, " 1 Data ", uv.Style{Fg: p.Primary, Bg: p.Bar, Attrs: bold})
					f.span(l.customer, 4, "2", uv.Style{Fg: p.Warning, Bg: p.Bg})
				}
				f.span(l.left+1, l.sql, marker+" SQL", uv.Style{Fg: p.Primary, Bg: p.Bar, Attrs: bold})
				f.span(l.left+17, l.sql, "F6 selection", uv.Style{Fg: p.Muted, Bg: p.Bar})
				f.span(l.left+4, l.sql+1, "SELECT", uv.Style{Fg: p.Primary, Bg: p.Bg, Attrs: bold})
				f.span(l.left+12, l.sql+1, "東", uv.Style{Fg: p.Fg, Bg: p.Bg, Attrs: uv.AttrReverse})
				f.span(l.left+14, l.sql+1, "京 Cafe\u0301'", uv.Style{Fg: p.Success, Bg: p.Selected})
			}
			check("editor", panelQuery, editor)

			step(m, controlKey('k'))
			const command = "Export SQL results as CSV"
			typeText(m, command)
			title := uv.Style{Fg: p.Primary, Bg: p.Sidebar, Attrs: bold}
			hint := uv.Style{Fg: p.Muted, Bg: p.Sidebar}
			check("palette", panelQuery, func(f cellFrame, l cellLayout) {
				// The wide palette has a preview beside the list. Below its
				// breakpoint the preview uses three rows above the hint.
				w, h := min(68, l.width-2), min(17, l.height-2)
				if l.width == 144 {
					w, h = 116, 14
				}
				x, y := (l.width-w)/2, (l.height-h)/2
				label := command
				if l.width == 32 {
					label = "Export SQL CSV"
				}
				help := "enter select   esc close"
				if l.width >= 68 {
					help = "* favorites  # catalog  @ SQL history  enter select  esc close"
				}
				f.span(0, 0, brand, uv.Style{Fg: p.Border})
				f.span(x, y, strings.Repeat(edge, w), uv.Style{Fg: p.Primary})
				f.span(x+2, y+1, "Command palette", title)
				f.span(x+4, y+3, marker+" "+label, uv.Style{Fg: p.Fg, Bg: p.Selected, Attrs: bold})
				if l.width == 144 {
					f.span(x+71, y+1, "Preview", title)
					f.span(x+71, y+3, "Target", hint)
					f.span(x+71, y+4, "Loaded SQL results", uv.Style{Fg: p.Fg, Bg: p.Sidebar})
				} else {
					f.span(x, y+4, strings.Repeat(" ", w), uv.Style{Fg: p.Fg, Bg: p.Sidebar})
					f.span(x+2, y+h-5, "Preview", title)
				}
				f.span(x+2, y+h-2, help, hint)
			})

			press(tea.KeyEnter)
			press(tea.KeyF4)
			press(tea.KeyDown)
			press(tea.KeySpace)
			check("masks", panelQuery, func(f cellFrame, l cellLayout) {
				w := min(88, l.width-2)
				x, y := (l.width-w)/2, (l.height-9)/2
				f.span(x, y, strings.Repeat(edge, w), uv.Style{Fg: p.Primary})
				f.span(x+2, y+1, "Mask fields · SQL results", title)
				f.span(x+2, y+2, "Mask as [REDACTED]", hint)
				f.span(x+4, y+3, "[ ] #1 city", uv.Style{Fg: p.Fg, Bg: p.Sidebar})
				f.span(x+2, y+4, "> [x] #2 orders", title)
				f.span(x+4, y+5, "[ ] #3 revenue", uv.Style{Fg: p.Fg, Bg: p.Sidebar})
				f.span(x+2, y+7, "enter OK  p profile  esc", hint)
				f.blankOutside(uv.Rect(x, y, w, 9))
			})
			press(tea.KeyEscape)
			check("restored", panelQuery, editor)
		})
	}
}
