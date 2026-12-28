package approval

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
)

// View keeps the selection stable while other requests arrive or expire.
// Arming an approval never carries across a resize or a change of selection.
type View struct {
	Inbox                 *Inbox
	Colors                bool
	pending               []*Request
	width, height, offset int
	lines                 []string
	armed                 bool
	single                bool
}

// Detail embeds the same read-to-end and confirmation controls for one
// request. The parent owns the event stream, withdrawal and return focus.
func Detail(r *Request, colors bool) *View {
	return &View{pending: []*Request{r}, Colors: colors, single: true}
}

func (m *View) Current() *Request {
	if len(m.pending) == 0 {
		return nil
	}
	return m.pending[0]
}

func (m *View) Init() tea.Cmd {
	if m.single {
		return nil
	}
	return func() tea.Msg {
		event, ok := <-m.Inbox.Events
		if !ok {
			return tea.Quit()
		}
		return event
	}
}

func (m *View) ready() bool { return m.width >= 32 && m.height >= 6 }

func (m *View) refresh() {
	m.armed, m.offset, m.lines = false, 0, nil
	if m.ready() && len(m.pending) > 0 {
		m.lines = listing(m.pending[0], m.width, m.Colors)
	}
}

func (m *View) remove(r *Request) {
	if i := slices.Index(m.pending, r); i >= 0 {
		m.pending = slices.Delete(m.pending, i, i+1)
		if i == 0 {
			m.refresh()
		}
	}
}

func (m *View) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.refresh()
	case Event:
		if msg.Removed {
			m.remove(msg.Request)
		} else {
			m.pending = append(m.pending, msg.Request)
			if len(m.pending) == 1 {
				m.refresh()
			}
		}
		return m, m.Init()
	case tea.KeyPressMsg:
		key := msg.String()
		if key == "q" || key == "ctrl+c" {
			return m, tea.Quit
		}
		if m.single && key == "esc" && !m.armed {
			m.remove(m.Current())
			break
		}
		if !m.ready() || len(m.pending) == 0 {
			break
		}
		r := m.pending[0]
		armed := m.armed
		m.armed = false
		page := m.height - 3
		end := max(0, len(m.lines)-page)
		switch key {
		case "tab":
			m.pending = append(m.pending[1:], r)
			m.refresh()
		case "j", "down":
			m.offset = min(end, m.offset+1)
		case "k", "up":
			m.offset = max(0, m.offset-1)
		case "pgdown", "space":
			m.offset = min(end, m.offset+page)
		case "pgup":
			m.offset = max(0, m.offset-page)
		case "a":
			m.armed = m.offset == end
		case "enter", "r":
			if key == "r" || armed {
				r.Decide(key == "enter" && time.Now().Before(r.Deadline))
				m.remove(r)
			}
		}
	}
	return m, nil
}

func (m *View) View() tea.View {
	v := tea.View{AltScreen: true}
	if m.width < 1 || m.height < 1 {
		return v
	}
	if !m.ready() {
		v.Content = ansi.Truncate("Resize to 32 x 6 or q to quit", m.width, "…")
		return v
	}
	if len(m.pending) == 0 {
		v.Content = "MCP approvals\nWaiting for requests    q quit"
		return v
	}
	r := m.pending[0]
	last := min(len(m.lines), m.offset+m.height-3)
	title := fmt.Sprintf("MCP  %s  %d pending", r.Tool, len(m.pending))
	navigation := "j/k scroll   Tab next   q quit"
	if m.single {
		title = "Private review  /  " + r.Tool
		navigation = "j/k scroll   Esc back   q quit"
	}
	footer := "a approve once   r reject"
	if m.armed {
		footer = "Enter approve once   Esc cancel"
	} else if last < len(m.lines) {
		footer = "More below   PgDn read  r reject"
	}
	if m.Colors {
		title = lipgloss.NewStyle().Bold(true).Foreground(theme.Active.Primary).Render(title)
		if m.armed {
			footer = lipgloss.NewStyle().Bold(true).Foreground(theme.Active.Warning).Render(footer)
		}
	}
	v.Content = strings.Join([]string{
		title, strings.Join(m.lines[m.offset:last], "\n"),
		navigation, footer,
	}, "\n")
	return v
}

// Keep every data line inside a gutter. Escape controls, bidi overrides,
// non-ASCII lookalikes and literal backslashes before syntax highlighting.
func listing(r *Request, width int, colors bool) []string {
	var lines []string
	add := func(label, value string) {
		s := label + "  " + strconv.QuoteToASCII(value)
		for len(s) > 0 {
			n := min(width-2, len(s))
			lines = append(lines, "| "+s[:n])
			s = s[n:]
		}
	}
	add("Target", r.Profile)
	add("Environment", r.Environment)
	if r.Connection != "" {
		add("Connection", r.Connection)
	}
	add("Scope", r.Scope)
	add("Limits", fmt.Sprintf("%d rows, %d JSON bytes", r.Rows, r.ResultBytes))
	if r.Tool == "propose_export" || r.Report != "" {
		if r.Tool == "propose_export" {
			add("Output", "Masked files, MCP receipt only")
		} else {
			add("Report", r.Report)
		}
		for _, p := range r.Params {
			add("Bind", p)
		}
		for _, label := range r.Masks {
			add("Mask", label)
		}
		add("New files", r.Directory)
		add("Formats", strings.Join(r.Formats, ", "))
		add("File bytes", strconv.FormatInt(r.FileBytes, 10))
		if r.CombinedBytes > 0 {
			add("Files + JSON bytes", strconv.FormatInt(r.CombinedBytes, 10))
		}
	} else {
		add("Output", "MCP rows, unmasked")
		if r.Page {
			add("Page", "enabled")
		}
		if r.PageToken != "" {
			add("Continuation", r.PageToken)
		}
	}
	add("Session", r.Session)
	if r.ActivityID != "" {
		add("Activity", r.ActivityID)
	}
	add("Request", r.Nonce)
	if r.ExpiresAt != nil {
		add("Grant expires", r.ExpiresAt.Format(time.RFC3339Nano))
	}
	add("Review by", r.Deadline.Local().Format(time.RFC3339))
	lines = append(lines, "SQL  (escaped, read only)")
	sql := strings.Split(r.SQL, "\n")
	for i, line := range sql {
		q := strconv.QuoteToASCII(line)
		sql[i] = strings.ReplaceAll(q[1:len(q)-1], `\"`, `"`)
	}
	code, _ := render.SQL(strings.Join(sql, "\n"), width, colors, -1, 0)
	return append(lines, code...)
}
