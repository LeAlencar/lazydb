package tui

import (
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

func hint(label, action string) key.Binding {
	return key.NewBinding(key.WithKeys(label), key.WithHelp(label, action))
}

var columnKeyHint = hint("F7", "columns")

var (
	showKeys     = hint("?", "help")
	explorerKeys = []key.Binding{hint("/", "filter"), hint("enter", "open"), hint("h/l", "fold/unfold"), hint("r", "refresh")}
	gridKeys     = []key.Binding{hint("hjkl", "move"), hint("enter", "record"), hint("y", "copy"), hint("g/G", "first/last"), hint("pgup/dn", "scroll")}
	tableKeys    = []key.Binding{hint("1–4", "data/columns/indexes/links"), hint("enter", "follow link"), hint("⌫", "previous table"), hint("P", "pin column"), hint("e", "edit cell"), hint("o", "parent row"), hint("V", "preview SQL"), hint("s", "sort"), hint("f", "filter · tab operator"), hint("F", "remove filter"), hint("=", "match cell"), hint("esc", "clear criteria"), hint("n/p", "next/prev page"), hint("r", "refresh")}
	editorKeys   = []key.Binding{hint("F5", "run"), hint("F2", "complete"), hint("F3", "search history"), hint("F4", "plan"), hint("ctrl+o", "results"), hint("ctrl+f", "expand"), hint("esc", "close"), hint("ctrl+enter", "run"), hint("ctrl+p/n", "history"), hint("ctrl+r", "clear"), hint("ctrl+x", "cancel query"), hint("F8/F9", "older/newer result"), hint("V", "result SQL while browsing")}
	globalKeys   = []key.Binding{showKeys, hint(":", "SQL"), hint("tab", "panel"), hint("shift+tab", "previous panel"), hint("c", "connect"), hint("t", "theme"), hint("q", "quit"), hint("b", "toggle explorer"), hint("F1", "help anywhere"), hint("ctrl+c", "quit"), hint("# / @", "catalog / history in palette")}
)

func (m Model) resultKeys() []key.Binding {
	return m.labels(slices.Concat([]key.Binding{columnKeyHint}, gridKeys, []key.Binding{hint("J", "inspect JSON")}))
}

func (m Model) isCockroachDB() bool {
	return m.workspace != nil && m.pool != nil && m.pool.Driver() == "cockroachdb"
}

func (m Model) sqlKeys() []key.Binding {
	keys := []key.Binding{hint("F5", "run all"), hint("F6", "run selection/statement"), hint("F10", "format SQL")}
	keys = append(keys, editorKeys[1:]...)
	keys = append(keys, hint("alt+up", "expand selection"), hint("alt+down", "shrink selection"))
	keys = append(keys, hint("alt+n", "select next occurrence"), hint("alt+e", "jump to SQL error"))
	if m.clickHouse() || m.isCockroachDB() {
		keys = slices.DeleteFunc(keys, func(k key.Binding) bool { return k.Help().Key == "F4" })
	}
	return append(keys, hint("F11", "compare SQL results"), hint("ctrl+g", "external editor"))
}

func helpModel() help.Model {
	h := help.New()
	t := theme.Active
	h.Styles.ShortKey = lipgloss.NewStyle().Bold(theme.Bold).Foreground(t.Primary)
	h.Styles.ShortDesc = lipgloss.NewStyle().Foreground(t.Muted)
	h.Styles.ShortSeparator = lipgloss.NewStyle().Foreground(t.Border)
	h.ShortSeparator = "  "
	h.Ellipsis = ""
	h.Styles.FullKey = h.Styles.ShortKey
	h.Styles.FullDesc = lipgloss.NewStyle().Foreground(t.Fg)
	return h
}

var workspaceKeys = []key.Binding{
	hint("c", "new tab"), hint("w", "jump"), hint("⌫", "history"), hint("n/p", "next/prev"), hint("z", "zoom"), hint("x", "close tab"), hint("h/j/k/l", "focus"), hint("1–9", "tab"), hint("b", "explorer"), hint("r", "reset splits"), hint("m", "query bookmarks"),
}

func (m Model) shortHelp() string {
	if m.filter != nil {
		return m.filterFooter()
	}
	if m.confirming {
		question, choices := "Close tab and discard draft?", "  y yes   esc cancel"
		if len(question+choices) > m.width-2 {
			question, choices = "Drop draft?", " y close esc cancel"
		}
		if len(m.buffers) > 1 {
			question, choices = "Drop all drafts?", " y yes esc no"
		}
		return " " + components.Title(question) + choices
	}
	if m.queryeditor.FocusMode() && !m.prefix {
		return m.sqlFocusHelp()
	}
	if g := m.activeGrid(); g != nil && g.Detail() && !m.prefix {
		return " " + components.Title(g.RecordHint(m.width-2))
	}
	h := helpModel()
	h.SetWidth(m.width - 2)
	var keys []key.Binding
	switch {
	case m.vimGrid() != nil:
		if pending := m.motionHelp(); pending != "" {
			return pending
		}
		keys = m.vimHints()
	case m.prefix:
		keys = m.workspaceHints()
		if m.activePanel == panelQuery {
			keys = append([]key.Binding{hint("e", "buffers"), hint("a", "new SQL"), hint("v", "split"), hint("o", "open SQL"), hint("f", "save")}, keys...)
			if m.split.other != nil {
				toggle := "collapse"
				if m.split.collapsed {
					toggle = "restore"
				}
				keys = []key.Binding{hint("tab", "other pane"), hint("v", toggle)}
				if m.sqlDivider() > 0 {
					keys = append(keys, hint("< >", "resize"))
				}
				keys = append(keys, hint("q", "close pane"), hint("e", "buffers"), hint("d", "close buffer"))
				keys = append(keys, m.workspaceHints()...)
			}
		}
	case m.sidebar.Filtering():
		keys = []key.Binding{hint("↑↓", "move"), hint("enter", "open"), hint("esc", "clear"), hint("F2", "Quick Look")}
	case m.activePanel == panelQuery && m.queryeditor.Browsing():
		keys = append([]key.Binding{hint("esc", "edit")}, m.resultKeys()...)
	case m.activePanel == panelQuery && m.queryeditor.MultiCursor():
		keys = []key.Binding{hint("esc", "one cursor")}
		if m.queryeditor.CanSelectNext() {
			keys = append(keys, hint("alt+n", "next"))
		} else {
			keys = append(keys, hint("ctrl+z", "undo"))
		}
	case m.activePanel == panelQuery && m.cancelQuery != nil:
		if data, _ := m.queryeditor.SelectedResult(); data != nil {
			keys = append(keys, hint("ctrl+o", "browse"))
		}
		keys = append(keys, hint("ctrl+f", "expand"), hint("esc", "close"), hint("F1", "help"))
	case m.activePanel == panelQuery && m.queryeditor.CanUndoCursors():
		keys = append([]key.Binding{hint("ctrl+z", "undo multiple edits")}, m.sqlKeys()...)
	case m.activePanel == panelQuery && m.queryeditor.CanUndoFormat():
		keys = append([]key.Binding{hint("ctrl+z", "undo format"), hint("F1", "help")}, m.sqlKeys()...)
	case m.activePanel == panelQuery:
		keys = append([]key.Binding{hint("F1", "help")}, m.sqlKeys()...)
	case m.activePanel == panelMain && m.tableview.TableName() != "" && m.tableview.Blocked():
		if m.tableview.ShowingSkeleton() && m.cancelQuery == nil {
			keys = append(keys, hint("ctrl+x", "cancel load"))
		} else if !m.tableview.Loading() {
			keys = append(keys, hint("r", "retry"))
		}
		keys = append(keys, hint("tab", "panel"), hint("1–4", "views"), showKeys)
	case m.activePanel == panelMain:
		keys = []key.Binding{showKeys, hint("ctrl+k", "palette"), hint("/", "find"), hint(":", "SQL")}
		if len(m.back) > 0 && !m.tableview.ShowingLinks() {
			keys[2] = hint("backspace", "back")
		}
		if m.tableview.ShowingLinks() {
			keys = append(keys, hint("enter", "follow"), hint("⌫", "back"), hint("1", "data"))
		} else {
			if m.tableview.DataActive() {
				if m.width < 37 {
					keys[1] = hint("^K", "palette")
				}
				keys = slices.Insert(keys, 1, columnKeyHint)
				keys = append(keys, hint("s", "sort"), hint("f", "filter"), hint("P", "pin"), hint("o", "parent"), hint("O", "children"), gridKeys[1], gridKeys[2])
			} else {
				keys = append(keys, gridKeys[1], gridKeys[2], hint("1–4", "views"))
			}
		}
		if m.tableview.DataActive() {
			keys = append(keys, hint("J", "JSON"))
		}
	default:
		keys = append(keys, showKeys, hint("ctrl+k", "palette"), globalKeys[1], globalKeys[2])
		keys = append(keys, explorerKeys...)
		keys = append(keys, globalKeys[4:7]...)
	}
	if !m.prefix && m.activePanel != panelQuery && !m.sidebar.Filtering() {
		if m.activePanel == panelMain && m.tableview.DataActive() {
			keys = append(keys, hint("V", "SQL preview"))
		}
		if m.clickHouse() && m.activePanel == panelMain {
			keys = slices.DeleteFunc(keys, clickHouseUnsupportedKey)
		}
		keys = m.labels(keys)
	}
	if !m.prefix {
		if m.activePanel == panelQuery && m.split.other != nil {
			panes := []key.Binding{hint("^B tab", "other pane")}
			switch {
			case m.split.collapsed:
				panes = append(panes, hint("^B v", "restore"))
			case m.sqlDivider() == 0 && m.width >= 2*minSQLPane+1:
				panes = append(panes, hint("ctrl+f", "show split"))
			case m.sqlDivider() == 0:
				panes = []key.Binding{hint("split", "needs 65 cols"), hint("^B tab", "swap")}
			}
			keys = append(panes, keys...)
		}
		switch {
		case m.cancelQuery != nil:
			keys = append([]key.Binding{hint("ctrl+x", "cancel")}, keys...)
		case m.cancelConnect != nil:
			keys = append([]key.Binding{hint("ctrl+x", "cancel connection")}, keys...)
		case m.hasTarget() && m.pool == nil && m.tableview.TableName() == "":
			// A compact tab strip can hide the connection outcome.
			return " " + ansi.Truncate(components.Title("F12")+" reconnect  "+m.statusbar.View(), m.width-2, "…")
		case m.failed&(schemaWork|pageWork|sqlWork) != 0:
			keys = append([]key.Binding{hint("F12", "reconnect")}, keys...)
		}
		if _, q := m.panelHeights(); q == 0 {
			// A layout can hide SQL while more rows are arriving.
			if data, _ := m.queryeditor.SelectedResult(); data != nil {
				if m.queryeditor.Running() {
					keys = append([]key.Binding{hint("SQL", "partial")}, keys...)
				} else if data.Truncated {
					keys = append([]key.Binding{hint("SQL", "truncated")}, keys...)
				}
			}
		}
	}
	if m.inbox.listener != nil && !m.prefix && !m.sidebar.Filtering() {
		keys = append([]key.Binding{hint("^K", "Inbox "+strconv.Itoa(len(m.inbox.pending)))}, keys...)
	}
	return " " + ansi.Truncate(h.ShortHelpView(keys), m.width-2, "…")
}

func (m Model) sqlFocusHelp() string {
	if m.vimGrid() != nil {
		if pending := m.motionHelp(); pending != "" {
			return pending
		}
	}
	keys := []key.Binding{hint("esc", "exit focus")}
	if m.queryeditor.Running() {
		keys = append(keys, hint("ctrl+x", "cancel"))
	}
	switch {
	case m.queryeditor.Completing():
		keys[0] = hint("esc", "close menu")
	case m.queryeditor.Browsing():
		if g := m.activeGrid(); g != nil && g.Detail() {
			if g.FindingField() {
				return " " + components.Title(g.RecordHint(m.width-2))
			}
			keys = append(keys, hint("enter", "grid"), hint("/", "field"))
		} else {
			keys = append(keys, hint("ctrl+o", "edit"), hint("enter", "record"), columnKeyHint)
		}
	case m.queryeditor.MultiCursor():
		keys[0] = hint("esc", "one cursor")
	default:
		if data, _ := m.queryeditor.SelectedResult(); data != nil && len(data.Columns) > 0 {
			keys = append(keys, hint("ctrl+o", "browse"))
		}
		if !m.queryeditor.Running() {
			keys = append(keys, m.sqlKeys()...)
		}
	}
	h := helpModel()
	h.SetWidth(m.width - 2)
	return " " + h.ShortHelpView(keys)
}

func (m Model) workspaceHints() []key.Binding {
	return append([]key.Binding{hint("s", "client workspaces"), hint("0", "Home"), hint(".", "location"), hint("/", "global search")}, workspaceKeys...)
}

func (m Model) helpLines() []string {
	tableKeys := append(tableKeys, hint("O", "child records"))
	if m.isCockroachDB() {
		tableKeys = slices.DeleteFunc(tableKeys, func(k key.Binding) bool { return k.Help().Key == "e" })
	}
	if m.clickHouse() {
		tableKeys = slices.DeleteFunc(tableKeys, clickHouseUnsupportedKey)
	}
	navigation := m.labels(append(globalKeys, hint("ctrl+k", "saved reports · edit theme"), hint("stats", "column profile in palette"), hint("F12", "reconnect this tab"), hint("*", "favorites in palette"), hint("ctrl+s", "star/unstar table or view")))
	if m.vimEnabled {
		navigation[0] = hint("?", "help outside grids")
		for i, binding := range tableKeys {
			switch binding.Help().Key {
			case "1–4":
				tableKeys[i] = hint("alt+1–4", "switch grid view")
			case "n/p":
				tableKeys[i] = hint("ctrl+n/p", "next/prev page")
			}
		}
	}
	h := helpModel()
	group := func(name string, keys []key.Binding) string {
		return components.Title(name) + "\n" + h.FullHelpView([][]key.Binding{keys})
	}
	left := group("Navigation", navigation) + "\n\n" + group("Explorer", m.labels(explorerKeys)) + "\n\n" + group("After ctrl+b", m.workspaceHints())
	left += "\n\n" + group("Quick Look", []key.Binding{
		hint("space", "Explorer, Data or results"), hint("F2", "Explorer filter or reports"), hint("esc", "return to selection"),
	})
	left += "\n\n" + group("Agent Inbox", []key.Binding{hint("ctrl+k", "search inbox for MCP reviews")})
	left += "\n\n" + group("Open record", []key.Binding{
		hint("←/→ or h/l", "previous/next row"), hint("↑/↓ or j/k", "scroll lines"),
		hint("/", "find field"), hint("n/N", "next/previous match"), hint("enter", "return to grid"),
	})
	left += "\n\n" + group("Cell viewer", []key.Binding{
		hint(m.motionKey("i"), "inspect loaded cell"), hint("t", "text or formatted"),
		hint("/", "find text"), hint("n/N", "next/previous match"), hint("esc/q", "return to grid"),
	})
	left += "\n\n" + group("Sample overview", []key.Binding{
		hint("overview", "histograms in palette"), hint("p", "open from export masks"),
		hint("enter", "column details"), hint("esc/q", "back/close"),
	})
	left += "\n\n" + group("Export SQL results", []key.Binding{
		hint("ctrl+k", "choose export"), hint("F2", "snapshot / rerun SQL"),
		hint("F3", "visible/all fields"), hint("F4", "mask fields"),
		hint("enter", "review"), hint("ctrl+y", "confirm"), hint("ctrl+x", "cancel export"),
	})
	right := group("Rows and columns", m.resultKeys()) + "\n\n" + group("Query Editor", append(m.sqlKeys(), hint("esc", "clear extra cursors"), hint("ctrl+z", "undo format or multi-edit"), hint("ctrl+k", "report template editor"))) + "\n\n" + group("Table", m.labels(tableKeys))
	files := []key.Binding{hint("[ / ]", "prev/next SQL buffer")}
	for _, a := range bufferActions {
		files = append(files, hint(a.key, a.title))
	}
	left += "\n\n" + group("SQL files after ctrl+b", files)
	left += "\n\n" + group("Pane layouts", []key.Binding{hint("ctrl+k", "save or apply a layout")})
	left += "\n\n" + group("SQL panes after ctrl+b", []key.Binding{
		hint("v", "split/collapse/restore"), hint("tab", "switch SQL pane"),
		hint("< >", "move divider left/right"), hint("q", "close pane only"),
	})
	right += "\n\n" + group("SQL focus mode", []key.Binding{
		hint("ctrl+k", "search for focus in SQL"), hint("ctrl+o", "edit / browse"), hint("esc", "restore tab layout"),
	})
	right += "\n\n" + group("SQL files", []key.Binding{hint("ctrl+s", "save SQL file"), hint("*", "unsaved changes")})
	if m.vimEnabled {
		right = group("Vim grids", m.vimKeys()) + "\n\n" + right
	}
	if m.width >= 68 {
		return strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, lipgloss.NewStyle().Width(m.width/2-2).Render(left), right), "\n")
	}
	return strings.Split(left+"\n\n"+right, "\n")
}

func (m Model) maxHelpOffset() int { return max(0, len(m.helpLines())-(m.height-4)) }

func (m Model) helpView() string {
	lines := m.helpLines()
	h := m.height - 4
	start := min(m.helpOffset, max(0, len(lines)-h))
	title := components.Title("Keyboard shortcuts") + "  " + components.Muted("esc close")
	footer := "F1 opens help while typing"
	if h < len(lines) {
		footer = "↑↓ scroll  ·  esc close"
	}
	return components.Panel(m.width, m.height, true, title+"\n"+strings.Join(lines[start:min(len(lines), start+h)], "\n")+"\n"+components.Muted(footer))
}
