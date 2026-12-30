package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/approval"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
)

var (
	operatorWide  = tea.WindowSizeMsg{Width: 120, Height: 25}
	operatorSmall = tea.WindowSizeMsg{Width: 32, Height: 12}
)

type operatorLayout struct {
	palette theme.Theme
	profile colorprofile.Profile
	bold    uint8
	marker  string
}

// Keep one set of full text snapshots. Check cells after color conversion
// for every profile, including the independent plain navigation markers.
func (o operatorLayout) frame(t *testing.T, name string, size tea.WindowSizeMsg, content string) cellFrame {
	t.Helper()
	if o.palette.Name == theme.Dark {
		path := filepath.Join("testdata", "layout", fmt.Sprintf("%dx%d-%s.golden", size.Width, size.Height, name))
		checkLayoutSnapshot(t, path, size, content)
	}
	return drawCells(t, size, content, o.profile)
}

func TestOperatorLayout(t *testing.T) {
	t.Cleanup(func() { theme.Configure(config.Appearance{}) })
	for _, tc := range []struct {
		name    string
		palette theme.Name
		reduced bool
	}{
		{"dark", theme.Dark, false},
		{"light-reduced", theme.Light, true},
		{"no-color-reduced", theme.Terminal, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TERM", "xterm-256color")
			t.Setenv("NO_COLOR", "")
			a := config.Appearance{Theme: string(tc.palette), ReducedMotion: tc.reduced, RelatedPreview: new(false), Mouse: new(false)}
			o := operatorLayout{theme.Palette(tc.palette), colorprofile.TrueColor, uv.AttrBold, "›"}
			if tc.palette == theme.Terminal {
				t.Setenv("NO_COLOR", "1")
				a.Icons, a.Bold, a.Italic = new(false), new(false), new(false)
				o = operatorLayout{theme.Theme{}, colorprofile.ASCII, 0, ">"}
			}
			o.reports(t, a)
			t.Run("approval", o.approval)
		})
	}
}

func (o operatorLayout) reports(t *testing.T, a config.Appearance) {
	const sql = `SELECT id, 'contact-' || id AS email
FROM orders WHERE id >= {{first:int}}
ORDER BY id`
	m, drive, _ := reportApp(t, sql)
	m.clientName, m.profileName = "North", "first"
	m.cfg.Clients = []config.Client{{Name: "North", Profiles: []string{"first"},
		Reports: []config.ClientResource{{Name: "orders", Label: "Orders 東京"}}}}
	reportProfiles(t, m)
	// The shared harness forces reduced motion during synchronous startup.
	t.Setenv("LAZYDB_REDUCE_MOTION", "")
	m.useAppearance(a)
	m.statusbar.SetExecDuration(0)
	step(m, operatorWide)
	key := bookmarkKeys(m, drive)
	p := o.palette
	title := uv.Style{Fg: p.Primary, Bg: p.Sidebar, Attrs: o.bold}
	body := uv.Style{Fg: p.Fg, Bg: p.Sidebar}
	hint := uv.Style{Fg: p.Muted, Bg: p.Sidebar}
	selected := uv.Style{Fg: p.Primary, Bg: p.Selected, Attrs: o.bold}
	check := func(name string, inspect func(cellFrame, bool)) {
		t.Run(name, func(t *testing.T) {
			before := m.View().Content
			for _, size := range []tea.WindowSizeMsg{operatorWide, operatorSmall} {
				step(m, size)
				t.Run(fmt.Sprintf("%dx%d", size.Width, size.Height), func(t *testing.T) {
					if m.activePanel != panelQuery || m.running != 0 || m.animating || m.reducedMotion != a.ReducedMotion {
						t.Fatal("lost SQL focus or unsettled view")
					}
					inspect(o.frame(t, name, size, m.View().Content), size == operatorSmall)
				})
			}
			step(m, operatorWide)
			if m.View().Content != before {
				t.Fatal("resize did not restore the wide frame")
			}
		})
	}

	key(":")
	m.queryeditor.SetQuery("SELECT 'draft only'")
	const route = "東京 Cafe\u0301 👩‍💻 → 京都 → 大阪"
	data := &db.QueryResult{
		Columns: []string{"id", "route"}, Rows: [][]string{{"1", "other row"}, {"2", route}},
		Truncated: true,
	}
	m.queryeditor.AddBatch("SELECT id, route", render.NewGrid(data), false)
	key(controlKey('o'), tea.KeyDown)
	grid := m.View().Content
	key(tea.KeySpace, tea.KeyDown)
	check("quick-look", func(f cellFrame, small bool) {
		x, y, value := 20, 11, route
		if small {
			x, y, value = 2, 6, "東京 Cafe\u0301 👩‍💻 …"
			f.span(16, y, value, uv.Style{Fg: p.Fg, Bg: p.Selected})
			f.span(21, 2, "Truncated", title)
			f.span(22, 10, "esc back", title)
		} else {
			f.span(34, 6, "North / first", hint)
			f.span(53, y, value, uv.Style{Fg: p.Fg, Bg: p.Selected})
			f.span(91, 7, "Truncated", title)
			f.span(92, 18, "esc back", title)
		}
		f.span(x, y, o.marker+" #2 route", selected)
	})
	key(tea.KeyEscape)
	if got, row, col := m.queryeditor.SelectedCell(); got != data || row != 1 || col != 0 ||
		!m.queryeditor.Browsing() || m.dialog != nil || m.View().Content != grid {
		t.Fatal("Quick Look moved the SQL result cursor")
	}

	key(tea.KeyEscape)
	editor := m.View().Content
	chooseTemplateEdit(t, m, drive, "orders")
	key(controlKey('p'), operatorWide)
	check("template-review", func(f cellFrame, small bool) {
		if small {
			f.span(3, 2, "Replace template?", title)
			f.span(3, 4, "History off", body)
			f.span(3, 9, "^Y replace h keep tab edit", hint)
			key(tea.KeyDown)
			scrolled := drawCells(t, operatorSmall, m.View().Content, o.profile)
			scrolled.span(3, 7, "reports/orders.sql", body)
			key(tea.KeyUp)
			return
		}
		f.span(18, 5, "Replace template?", title)
		f.span(18, 7, "History off", body)
		f.span(18, 10, "reports/orders.sql", body)
		f.span(18, 19, "^Y replace  h keep  tab edit", hint)
	})
	key(tea.KeyEscape)
	if m.dialog != nil || m.View().Content != editor {
		t.Fatal("template review lost the editor")
	}

	key(controlKey('k'), "report center", tea.KeyEnter, "ord")
	check("report-center", func(f cellFrame, small bool) {
		f.span(2, 2, "North / first", body)
		f.span(2, 5, o.marker+" Orders 東京", uv.Style{Fg: p.Fg, Bg: p.Selected, Attrs: o.bold})
		if !small {
			f.span(2, 17, "Template  orders · required masks 1", title)
		}
		f.span(2, f.Height()-2, "enter review   esc close", hint)
	})
	center := m.View().Content
	key(tea.KeyEnter)
	if m.dialog == nil || m.dialog.report == nil || m.dialog.report.name != "orders" {
		t.Fatal("did not open the selected template")
	}
	reviewReport(t, m, "102")
	check("report-review", func(f cellFrame, small bool) {
		x, target, masks, action := 18, 10, 12, 16
		if small {
			x, target, masks, action = 3, 4, 7, 9
		}
		f.span(x, target, "Target  North / first", body)
		f.span(x, masks, "Masks   required: email", body)
		f.span(x, action, "^Y preview  tab edit  esc", hint)
	})
	key(controlKey('y'), tea.KeyDown)
	check("report-sample", func(f cellFrame, small bool) {
		id, email := 16, 22
		if small {
			id, email = 9, 15
		}
		f.span(2, 3, "Target  North / first", body)
		f.span(2, 4, "Masks   required: email", body)
		f.span(2, 5, "5/5 rows · truncated", title)
		f.span(2, 8, o.marker, selected)
		f.span(id, 8, "103", uv.Style{Fg: p.Primary, Bg: p.Selected, Attrs: o.bold | uv.AttrReverse})
		f.span(email, 8, "[REDACTED]", uv.Style{Fg: p.Fg, Bg: p.Selected})
		f.span(2, f.Height()-2, "e export  c chart  tab edit", hint)
	})
	key(tea.KeyEscape)
	if m.dialog != nil || m.View().Content != center {
		t.Fatal("sample did not restore the filtered template selection")
	}
	key(tea.KeyEscape)
	if m.picker != nil || m.activePanel != panelQuery || m.queryeditor.Browsing() || m.View().Content != editor {
		t.Fatal("Report Center did not restore the SQL editor")
	}
}

// The approval view returns only occupied lines. Reject overflow before
// padding the unused terminal cells for the same frame checks as the TUI.
func (o operatorLayout) approval(t *testing.T) {
	r := &approval.Request{}
	r.Operation = approval.Operation{
		Tool: "run_report", Profile: "North / first", Environment: "demo", Scope: "reports",
		Report: "orders", Params: []string{"first=102"}, Masks: []string{"email"},
		Directory: "out", Formats: []string{"csv"}, Rows: 5, ResultBytes: 4096, FileBytes: 65536,
		SQL: "SELECT id, email FROM orders WHERE id >= ?",
	}
	r.Session, r.Nonce = "demo-session", "request-2"
	r.Deadline = time.Date(2030, 4, 5, 12, 0, 0, 0, time.UTC)
	m := &approval.View{Colors: o.profile != colorprofile.ASCII}
	// Feed events directly. Never start the inbox listener or send a decision.
	m.Update(approval.Event{Request: &approval.Request{}})
	m.Update(approval.Event{Request: r})
	m.Update(operatorWide)
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	view := func(size tea.WindowSizeMsg) string {
		t.Helper()
		m.Update(size)
		if m.Current() != r {
			t.Fatal("lost selected approval")
		}
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) > size.Height {
			t.Fatal("approval exceeds terminal height")
		}
		for len(lines) < size.Height {
			lines = append(lines, "")
		}
		for i, line := range lines {
			if ansi.StringWidth(line) > size.Width {
				t.Fatalf("approval exceeds %d cells on line %d", size.Width, i+1)
			}
			// The wide listing formats this fixed deadline in the local zone.
			line = strings.Replace(line, r.Deadline.Local().Format(time.RFC3339), r.Deadline.Format(time.RFC3339), 1)
			lines[i] = line + strings.Repeat(" ", size.Width-ansi.StringWidth(line))
		}
		return strings.Join(lines, "\n")
	}
	check := func(size tea.WindowSizeMsg, content string, maskRow, actionRow int, action string) {
		t.Helper()
		f := o.frame(t, "approval", size, content)
		f.span(0, 0, "MCP  run_report  2 pending", uv.Style{Fg: o.palette.Primary, Attrs: o.bold})
		f.span(0, 1, `| Target  "North / first"`, uv.Style{})
		f.span(0, maskRow, `| Mask  "email"`, uv.Style{})
		f.span(0, actionRow, action, uv.Style{})
	}
	first := view(operatorWide)
	check(operatorWide, first, 7, 17, "a approve once   r reject")
	m.Update(tea.KeyPressMsg{Code: 'a'})
	if !strings.Contains(m.View().Content, "Enter approve once") {
		t.Fatal("missing confirmation")
	}
	check(operatorSmall, view(operatorSmall), 8, 11, "More below   PgDn read  r reject")
	if view(operatorWide) != first {
		t.Fatal("resize should disarm confirmation and retain the selected request")
	}
}
