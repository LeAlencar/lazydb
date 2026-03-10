package tui

import (
	"charm.land/bubbles/v2/help"
	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/tui/components/connmanager"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
	"github.com/lealencar/lazydb/internal/tui/components/statusbar"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

// panel represents which panel currently has focus.
type panel int

const (
	panelSidebar panel = iota
	panelMain
	panelQuery
)

// Model is the root Bubble Tea model for lazydb.
type Model struct {
	cfg         *config.Config
	keys        KeyMap
	help        help.Model
	activePanel panel
	showHelp    bool
	showQuery   bool

	// Sub-models
	sidebar     sidebar.Model
	tableview   tableview.Model
	queryeditor queryeditor.Model
	connmanager connmanager.Model
	statusbar   statusbar.Model

	width  int
	height int
}

// New creates the root application model.
func New(cfg *config.Config) Model {
	keys := DefaultKeyMap()
	return Model{
		cfg:         cfg,
		keys:        keys,
		help:        help.New(),
		activePanel: panelSidebar,
		sidebar:     sidebar.New(),
		tableview:   tableview.New(),
		queryeditor: queryeditor.New(),
		connmanager: connmanager.New(cfg),
		statusbar:   statusbar.New(cfg),
	}
}

// Init runs startup commands.
func (m Model) Init() tea.Cmd {
	return nil
}

// Update handles incoming messages and updates state.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tea.KeyMsg:
		switch {
		case msg.String() == "ctrl+c", msg.String() == "q":
			return m, tea.Quit

		case msg.String() == "tab":
			m.activePanel = (m.activePanel + 1) % 2
			return m, nil

		case msg.String() == "shift+tab":
			m.activePanel = (m.activePanel + 1) % 2
			return m, nil

		case msg.String() == "?":
			m.showHelp = !m.showHelp
			return m, nil

		case msg.String() == ":":
			m.showQuery = !m.showQuery
			if m.showQuery {
				m.activePanel = panelQuery
			} else {
				m.activePanel = panelSidebar
			}
			return m, nil
		}
	}

	// Delegate to the focused panel
	var cmd tea.Cmd
	switch m.activePanel {
	case panelSidebar:
		m.sidebar, cmd = m.sidebar.Update(msg)
	case panelMain:
		m.tableview, cmd = m.tableview.Update(msg)
	case panelQuery:
		m.queryeditor, cmd = m.queryeditor.Update(msg)
	}

	return m, cmd
}

// View renders the full terminal UI.
func (m Model) View() tea.View {
	if m.width == 0 {
		return tea.NewView("Loading…")
	}

	sidebarView := m.sidebar.View()
	mainView := m.tableview.View()

	top := lipglossRow(sidebarView, mainView, m.width)

	helpView := m.help.ShortHelpView(m.keys.ShortHelp())
	status := m.statusbar.View(m.width)

	sections := []string{top, status, helpView}
	if m.showQuery {
		sections = []string{top, m.queryeditor.View(), status, helpView}
	}

	return tea.NewView(joinVertical(sections...))
}

func lipglossRow(left, right string, totalWidth int) string {
	sidebarWidth := totalWidth / 4
	mainWidth := totalWidth - sidebarWidth - 3 // 3 for borders/gap
	_ = mainWidth
	return left + right
}

func joinVertical(parts ...string) string {
	result := ""
	for _, p := range parts {
		result += p + "\n"
	}
	return result
}
