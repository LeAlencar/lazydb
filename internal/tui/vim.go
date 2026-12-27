package tui

import (
	"strconv"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/grid"
)

const maxMotionCount = 9999

// Only the focused grid owns a pending command and its last search. A
// replacement page or result ends that lifetime, even with identical labels.
type gridMotion struct {
	source       *db.QueryResult
	count        int
	prompt, text string
	last         string
	backward     bool
	notice       string
}

func (m Model) vimGrid() *grid.Model {
	if !m.vimEnabled || m.connmanager.Active() || m.showHelp || m.prefix || m.confirming ||
		m.picker != nil || m.dialog != nil || m.tree != nil || m.columns != nil || m.filter != nil || m.sidebar.Filtering() {
		return nil
	}
	switch m.activePanel {
	case panelMain:
		return m.tableview.BrowseGrid()
	case panelQuery:
		if g := m.queryeditor.ColumnGrid(); g != nil && !g.Detail() {
			return g
		}
	}
	return nil
}

func (m *Model) checkMotion(msg tea.Msg) {
	if g := m.vimGrid(); g == nil || g.Data != m.motion.source {
		m.motion = gridMotion{}
		return
	}
	switch msg.(type) {
	case tea.MouseClickMsg, tea.MouseWheelMsg, tea.BlurMsg:
		m.motion.cancel()
	}
}

func (v *gridMotion) cancel() {
	v.count, v.prompt, v.text, v.notice = 0, "", "", ""
}

// A custom browser action always wins, including on digits. The default
// Explorer slash moves to the Explorer pane while Vim navigation is active.
func (m Model) motionKey(k string) string {
	if m.keyAction[k] == "" || k == "/" && m.keyAction[k] == "/" && m.cfg.Keybindings["find"] == "" {
		return k
	}
	return "alt+" + k
}

func (m Model) nextPageKey() string {
	if m.vimEnabled && m.tableview.BrowseGrid() != nil {
		return "ctrl+n"
	}
	return "n"
}

func (m *Model) vimInput(msg tea.Msg) (tea.Cmd, bool) {
	g := m.vimGrid()
	if g == nil {
		return nil, false
	}
	v := &m.motion
	switch e := msg.(type) {
	case tea.KeyReleaseMsg:
		return nil, true
	case tea.PasteMsg:
		if v.prompt != "" {
			v.appendText(e.Content)
		} else {
			v.cancel()
		}
		return nil, true
	case tea.KeyPressMsg:
		key := e.String()
		width := m.width - m.leftWidth() - 1
		v.notice = ""
		if key == "esc" && (v.prompt != "" || v.count > 0) {
			v.cancel()
			return nil, true
		}
		if v.prompt != "" {
			return nil, v.editSearch(e, g, width)
		}
		// Some terminals report Alt+N as Alt+Shift+n with no text.
		if e.Mod == tea.ModAlt|tea.ModShift && e.ShiftedCode != 0 {
			key = "alt+" + string(e.ShiftedCode)
		}
		if m.activePanel == panelMain {
			switch key {
			case "alt+1", "alt+2", "alt+3", "alt+4":
				v.cancel()
				m.tableview.SelectTab(int(key[len(key)-1] - '1'))
				return nil, true
			case "ctrl+n", "ctrl+p":
				v.cancel()
				var cmd tea.Cmd
				m.tableview, cmd = m.tableview.Update(tea.KeyPressMsg{Code: e.Code})
				return cmd, true
			}
		}
		k := strings.TrimPrefix(key, "alt+")
		if key != m.motionKey(k) {
			v.cancel()
			return nil, false
		}
		v.source = g.Data
		if len(k) == 1 && k[0] >= '0' && k[0] <= '9' && (k != "0" || v.count > 0) {
			v.count = min(maxMotionCount, v.count*10+int(k[0]-'0'))
			return nil, true
		}
		switch k {
		case "/", "?":
			v.prompt = k
			return nil, true
		case "n", "N":
			v.find(g, v.backward != (k == "N"), width)
			return nil, true
		}
		count := v.count
		v.count = 0
		return nil, g.Move(k, count, width)
	}
	return nil, false
}

func (v *gridMotion) editSearch(e tea.KeyPressMsg, g *grid.Model, width int) bool {
	switch e.String() {
	case "tab", "shift+tab", "ctrl+o", "f1", "f7", "f8", "f9":
		v.cancel()
		return false
	case "enter":
		if v.text != "" {
			v.last = v.text
		}
		v.backward = v.prompt == "?"
		v.find(g, v.backward, width)
	case "ctrl+u":
		v.text = ""
	case "backspace":
		last := 0
		for clusters := uniseg.NewGraphemes(v.text); clusters.Next(); {
			last, _ = clusters.Positions()
		}
		v.text = v.text[:last]
	default:
		v.appendText(e.Text)
	}
	return true
}

func (v *gridMotion) appendText(text string) {
	const limit = 256
	runes := []rune(v.text + render.Cell(text))
	v.text = string(runes[:min(len(runes), limit)])
}

func (v *gridMotion) find(g *grid.Model, backward bool, width int) {
	count := v.count
	v.cancel()
	switch {
	case v.last == "":
		v.notice = "No previous search"
	case !g.Find(v.last, backward, count, width):
		v.notice = "No match"
	}
}

func (m Model) motionHelp() string {
	v := m.motion
	count := ""
	if v.count > 0 {
		count = strconv.Itoa(v.count)
	}
	if v.prompt != "" {
		hint := "enter find  esc cancel"
		if m.width < 48 {
			hint = "enter  esc cancel"
		}
		// A double-width glyph can straddle the left truncation boundary.
		room := m.width - len(hint) - len(count) - 7
		text := ansi.TruncateLeft(v.text, max(0, ansi.StringWidth(v.text)-room+1), "…")
		prompt := components.Title(count+v.prompt) + text + components.Title(theme.Symbol("▏", "_"))
		return " " + components.Across(m.width-2, prompt, components.Muted(hint))
	}
	if count != "" {
		return " " + components.Title("Vim "+count) + "  motion  esc cancel"
	}
	if v.notice != "" {
		return " " + components.Title("Vim") + "  " + v.notice
	}
	return ""
}

func (m Model) vimHints() []key.Binding {
	keys := []key.Binding{hint("Vim", "alt+1–4 views"), hint("F1", "help")}
	if m.activePanel == panelQuery {
		keys[0] = hint("Vim", "esc edit")
	}
	keys = append(keys, hint(m.motionKey("/")+" ?", "find"), hint("n/"+m.motionKey("N"), "repeat"), hint("3j", "move 3 rows"))
	if m.activePanel == panelMain && m.tableview.DataActive() {
		keys = append(keys, hint("ctrl+n/p", "page"))
	}
	return append(keys, columnKeyHint, hint("ctrl+k", "palette"))
}

func (m Model) vimKeys() []key.Binding {
	return []key.Binding{
		hint("3j", "repeat hjkl or arrows"),
		hint("3g/3G", "go to row 3"),
		hint(m.motionKey("0")+" "+m.motionKey("$"), "first/last column"),
		hint(m.motionKey("/")+" ?", "find forward/back"),
		hint("n/"+m.motionKey("N"), "repeat/reverse"),
		hint("esc", "cancel count/search"),
		hint("ctrl+k", "toggle Vim navigation"),
	}
}
