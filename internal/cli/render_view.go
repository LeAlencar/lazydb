package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/cellview"
	"github.com/lealencar/lazydb/internal/tui/components/grid"
)

// When stdin supplied data, let Bubble Tea open the controlling terminal for
// keys. Never attach a data file to the terminal event decoder.
func (p printer) browseTerminal(ctx context.Context, in io.Reader, name string, model tea.Model) int {
	opts := []tea.ProgramOption{tea.WithContext(ctx), tea.WithOutput(p.out)}
	if isTerminal(in) {
		opts = append(opts, tea.WithInput(in))
	}
	if _, err := tea.NewProgram(model, opts...).Run(); err != nil && ctx.Err() == nil {
		return report(p.err, false, 1, fmt.Errorf("cannot run interactive %s, check the controlling terminal", name))
	}
	return 0
}

// The grid owns the already limited and masked snapshot. Search coordinates
// refer to source columns, including when labels repeat or a column is pinned.
type renderView struct {
	grid          grid.Model
	cell          *cellview.Model
	format        string
	width, height int
	pinned        int
	mouse         bool
	input         textinput.Model
	query         string
	matches       []int
	notice        string
}

func newRenderView(data *db.QueryResult, format string) *renderView {
	input := textinput.New()
	input.Prompt = "/ "
	input.Placeholder = "Find in cells"
	input.CharLimit = 256
	input.SetVirtualCursor(true)
	components.StyleFilter(&input)
	styles := input.Styles()
	styles.Cursor.Blink = false
	input.SetStyles(styles)
	return &renderView{
		grid: grid.New(data), format: strings.ToUpper(format), pinned: -1,
		mouse: os.Getenv("LAZYDB_MOUSE") != "0", input: input,
	}
}

func (m *renderView) Init() tea.Cmd { return nil }

func (m *renderView) gridHeight() int { return max(1, m.height-3) }

func (m *renderView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if !m.input.Focused() && cellInput(&m.cell, &m.grid, msg, m.width, m.height) {
		return m, nil
	}
	if m.grid.FieldInput(msg) {
		m.notice = ""
		return m, nil
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.input.SetWidth(max(1, m.width-5))
		m.input.SetCursor(m.input.Position())
	case grid.CopiedMsg:
		m.notice = "Cell copied"
	case grid.CopyErrMsg:
		m.notice = "Clipboard unavailable"
	case tea.KeyPressMsg:
		return m, m.key(msg)
	case tea.MouseMsg:
		if m.mouse && !m.input.Focused() && m.width >= 24 && m.height >= 5 {
			e := msg.Mouse()
			if e.X >= 0 && e.X < m.width && e.Y >= 1 && e.Y <= m.gridHeight() {
				m.notice = ""
				switch msg.(type) {
				case tea.MouseClickMsg:
					if e.Button == tea.MouseLeft {
						m.grid.Click(e.X, e.Y-1, m.width, m.gridHeight())
					}
				case tea.MouseWheelMsg:
					m.grid.Wheel(e.Button, e.X, e.Y-1, m.width, m.gridHeight())
				}
			}
		}
	default:
		if m.input.Focused() {
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			return m, cmd
		}
	}
	return m, nil
}

func (m *renderView) key(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	m.notice = ""
	if key == "ctrl+c" {
		return tea.Quit
	}
	if m.input.Focused() {
		switch key {
		case "esc":
			m.input.Blur()
		case "enter":
			m.input.Blur()
			m.find(m.input.Value())
		default:
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			return cmd
		}
		return nil
	}
	switch key {
	case "q":
		return tea.Quit
	case "esc":
		if m.grid.Detail() {
			return m.grid.Key("enter", m.width, m.gridHeight())
		}
		if m.query != "" {
			m.find("")
			return nil
		}
		return tea.Quit
	}
	if m.height < 5 || m.width < 24 {
		return nil
	}
	if !m.grid.Detail() {
		switch key {
		case "/":
			m.input.SetValue("")
			return m.input.Focus()
		case "n", "N":
			m.nextMatch(key == "N")
			return nil
		case "P":
			_, c := m.grid.Cursor()
			if m.pinned == c {
				c = -1
			}
			m.pinned = c
			m.grid.Pin(c)
			return nil
		}
	}
	return m.grid.Key(key, m.width, m.gridHeight())
}

// Search once on Enter, never on repaint or on each keystroke. The flattened
// index takes at most one integer per input cell, even for very common terms.
func (m *renderView) find(term string) {
	m.query, m.matches = term, nil
	if term == "" {
		return
	}
	needle := strings.ToLower(term)
	cols := len(m.grid.Data.Columns)
	for r, row := range m.grid.Data.Rows {
		for c := range row {
			if strings.Contains(strings.ToLower(m.grid.Field(r, c)), needle) {
				m.matches = append(m.matches, r*cols+c)
			}
		}
	}
	if len(m.matches) > 0 {
		m.grid.SetCursor(m.matches[0]/cols, m.matches[0]%cols)
	}
}

func (m *renderView) matchPosition() (int, bool) {
	r, c := m.grid.Cursor()
	return slices.BinarySearch(m.matches, r*len(m.grid.Data.Columns)+c)
}

func (m *renderView) nextMatch(back bool) {
	if len(m.matches) == 0 {
		return
	}
	i, hit := m.matchPosition()
	if back {
		i--
	} else if hit {
		i++
	}
	pos := m.matches[(i+len(m.matches))%len(m.matches)]
	n := len(m.grid.Data.Columns)
	m.grid.SetCursor(pos/n, pos%n)
}

func (m *renderView) header() string {
	data := m.grid.Data
	left := components.Title("lazydb") + "  " + components.Muted(m.format)
	if m.grid.Detail() {
		left = components.Title("Record")
	}
	if data.Truncated {
		warning := lipgloss.NewStyle().Bold(theme.Bold).Foreground(theme.Active.Warning).Render("truncated")
		if m.width < 52 {
			left = warning
		} else {
			left += "  " + warning
		}
	}
	r, c := m.grid.Cursor()
	pos := fmt.Sprintf("%d/%d", min(r+1, len(data.Rows)), len(data.Rows))
	if full := fmt.Sprintf("row %s  ·  col %d/%d", pos, c+1, len(data.Columns)); ansi.StringWidth(left)+ansi.StringWidth(full)+4 <= m.width {
		pos = full
	} else if ansi.StringWidth(left)+len(pos)+4 > m.width && !data.Truncated {
		left = components.Title(m.format)
	}
	return components.Bar(m.width, left, pos)
}

func (m *renderView) status() string {
	if m.input.Focused() {
		return components.Bar(m.width, m.input.View(), "")
	}
	if m.notice != "" {
		return components.Bar(m.width, components.Title(m.notice), "")
	}
	if m.query != "" && !m.grid.Detail() {
		info, selected := "No matches", ""
		if len(m.grid.Data.Rows) > 0 {
			r, c := m.grid.Cursor()
			selected = m.grid.Field(r, c)
		}
		if i, hit := m.matchPosition(); hit {
			info = fmt.Sprintf("%d/%d", i+1, len(m.matches))
		} else if len(m.matches) > 0 {
			info = fmt.Sprintf("%d matches", len(m.matches))
		}
		return components.Bar(m.width, components.Title(info)+"  / "+render.Cell(m.query), selected)
	}
	r, c := m.grid.Cursor()
	if len(m.grid.Data.Rows) == 0 {
		return components.Bar(m.width, "No rows", fmt.Sprintf("%d columns", len(m.grid.Data.Columns)))
	}
	label := render.Cell(m.grid.Data.Columns[c])
	if label == "" {
		label = fmt.Sprintf("Column %d", c+1)
	}
	return components.Bar(m.width, components.Title(ansi.Truncate(label, m.width/3, "…"))+"  "+m.grid.Field(r, c), "")
}

func (m *renderView) hints() string {
	switch {
	case m.input.Focused():
		return "enter find  esc cancel"
	case m.grid.Detail():
		return m.grid.RecordHint(m.width - 1)
	case m.query != "" && m.width < 51:
		return "n/N jump  esc clear  q"
	case m.query != "":
		return "n/N next/prev  esc clear  enter record  q quit"
	case m.width < 46:
		return "/ find  ↵ row  q quit"
	case m.width < 72:
		return "↑↓←→ move  / find  enter row  y copy  q quit"
	default:
		return "↑↓←→ move   / find   enter record   i cell   P pin   y copy   q quit"
	}
}

func (m *renderView) View() tea.View {
	return m.frame(m.header, m.status, m.hints)
}

func (m *renderView) frame(header, status, hints func() string) tea.View {
	v := tea.View{AltScreen: true}
	if m.width <= 0 || m.height <= 0 {
		return v
	}
	if m.width < 24 || m.height < 5 {
		v.Content = ansi.Truncate("Resize to 24 × 5 or q to quit", m.width, "…")
		return v
	}
	if m.cell != nil {
		v.Content = m.cell.View(m.width, m.height)
		return v
	}
	if m.mouse {
		v.MouseMode = tea.MouseModeCellMotion
	}
	h := m.gridHeight()
	body := components.Surface(m.width, h, theme.Active.Bg, m.grid.View(m.width, h))
	footer := components.Surface(m.width, 1, theme.Active.Bg, " "+components.Muted(hints()))
	v.Content = strings.Join([]string{header(), body, status(), footer}, "\n")
	return v
}

// Both offline viewers inspect the already masked grid and keep any field
// or cell search local to the pane that started it.
func cellInput(cell **cellview.Model, g *grid.Model, msg tea.Msg, w, h int) bool {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		if k.String() == "ctrl+c" {
			return false
		}
		if *cell == nil && k.String() == "i" && !g.FindingField() && w >= 24 && h >= 5 {
			*cell = g.InspectCell()
			return true
		}
	}
	if *cell != nil {
		switch msg.(type) {
		case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg:
			if (*cell).Input(msg, w, h) {
				*cell = nil
			}
			return true
		}
	}
	return false
}
