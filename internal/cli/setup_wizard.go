package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/secretref"
	"github.com/lealencar/lazydb/internal/tui/components"
)

type setupStep int

const (
	chooseSource setupStep = iota
	enterName
	enterSource
	reviewProfile
)

type setupWizard struct {
	status          setupStatus
	step            setupStep
	selected        int
	width, height   int
	name, value     textinput.Model
	message         string
	preview         config.Connection
	done, confirmed bool
}

func newSetupWizard(status setupStatus) *setupWizard {
	input := textinput.New()
	input.SetVirtualCursor(true)
	input.CharLimit = 4097 // Reject overlong values rather than saving a valid prefix.
	input.Prompt = "› "
	input.KeyMap.Paste.SetEnabled(false) // Only accept direct terminal input and bracketed paste.
	styles := input.Styles()
	styles.Cursor.Blink = false
	input.SetStyles(styles)
	input.Focus()
	m := &setupWizard{status: status, name: input, value: input}
	m.name.Placeholder = "analytics"
	return m
}

// Plan a one-entry import to share its source allowlist, local file checks,
// public name policy, duplicate detection and preservation of active selection.
// Keep existing profiles and inline credentials out of the terminal model.
func (m *setupWizard) plan() (*config.Config, error) {
	if len(m.value.Value()) > 4096 {
		return nil, errors.New("use a setting of at most 4096 bytes")
	}
	cfg, err := config.LoadForImport()
	if err != nil {
		return nil, profileError(err)
	}
	source := m.status.Sources[m.selected].ID
	entry := map[string]any{"name": m.name.Value(), source: m.value.Value(), "production": m.preview.Production}
	raw, err := json.Marshal(map[string]any{"version": 1, "profiles": []any{entry}})
	if err != nil {
		return nil, errors.New("cannot prepare the profile")
	}
	next, _, err := cfg.PlanImport(raw)
	if err != nil {
		return nil, errors.New(strings.TrimPrefix(err.Error(), "profiles[0]: "))
	}
	return next, nil
}

func (m *setupWizard) Init() tea.Cmd { return nil }

func (m *setupWizard) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.done {
		return m, nil
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.name.SetWidth(max(1, m.width-4))
		m.value.SetWidth(max(1, m.width-4))
		m.name.SetCursor(m.name.Position())
		m.value.SetCursor(m.value.Position())
		return m, nil
	case tea.KeyPressMsg:
		key := msg.String()
		m.message = ""
		switch key {
		case "ctrl+c", "ctrl+d", "esc":
			m.done = true
			return m, tea.Quit
		case "shift+tab":
			if m.step > chooseSource {
				m.step--
			}
			return m, nil
		}
		if !m.fits() {
			return m, nil
		}
		switch m.step {
		case chooseSource:
			switch key {
			case "up", "k":
				m.selected = max(0, m.selected-1)
			case "down", "j":
				m.selected = min(len(m.status.Sources)-1, m.selected+1)
			case "enter":
				switch m.status.Sources[m.selected].ID {
				case "demo", "keyring":
					m.done, m.confirmed = true, true
					return m, tea.Quit
				case "env":
					m.value.Placeholder = "DATABASE_URL"
				case "sqlite":
					m.value.Placeholder = "./data.db"
				case "secret_ref":
					m.value.Placeholder = "op://work/app/url"
				}
				m.preview = config.Connection{}
				m.value.Reset()
				m.step = enterName
			}
			return m, nil
		case enterName:
			if key == "enter" {
				if config.ValidateConnectionName(m.name.Value()) != nil {
					m.message = "Choose a public profile name without credentials."
				} else {
					m.step = enterSource
				}
				return m, nil
			}
		case enterSource:
			if key == "enter" {
				next, err := m.plan()
				if err != nil {
					m.message = err.Error()
				} else {
					m.preview = next.Connections[len(next.Connections)-1]
					m.step = reviewProfile
				}
				return m, nil
			}
		case reviewProfile:
			switch key {
			case "p":
				m.preview.Production = !m.preview.Production
			case "ctrl+y":
				if !m.reviewFits() {
					return m, nil
				}
				m.done, m.confirmed = true, true
				return m, tea.Quit
			}
			return m, nil
		}
	case tea.PasteMsg:
		if m.step != enterName && m.step != enterSource {
			return m, nil
		}
		// Apply the public-name credential checks before rendering pasted
		// text. Only a validated external reference may include a scheme.
		ref := m.step == enterSource && m.status.Sources[m.selected].ID == "secret_ref"
		if config.ValidateConnectionName(msg.Content) != nil && !(ref && secretref.Reference(msg.Content).Validate() == nil) {
			m.message = "Paste one public setting, without credentials."
			return m, nil
		}
	}
	var cmd tea.Cmd
	switch m.step {
	case enterName:
		m.name, cmd = m.name.Update(msg)
	case enterSource:
		m.value, cmd = m.value.Update(msg)
	}
	return m, cmd
}

func (m *setupWizard) fits() bool { return m.width >= 48 && m.height >= 14 }

func (m *setupWizard) review() string {
	c := m.preview
	value := m.value.Value()
	if c.Driver == "sqlite" {
		value = c.Database
	}
	production := "off"
	if c.Production {
		production = "ON"
	}
	return fmt.Sprintf("Review new profile\n\nName          %s\nSource        %s\nSetting       %q\nProduction    %s\n\n"+
		"Press p to toggle confirmation before running SQL in the browser.",
		c.Name, m.status.Sources[m.selected].Label, value, production)
}

// Keep the whole preview visible when accepting Ctrl+Y, including on resize.
func (m *setupWizard) reviewFits() bool {
	return strings.Count(ansi.Wrap(m.review(), m.width, ""), "\n")+3 <= m.height
}

func (m *setupWizard) View() tea.View {
	v := tea.View{AltScreen: true}
	if !m.fits() {
		v.Content = ansi.Truncate("Resize to 48 × 14 or Esc to cancel", max(0, m.width), "…")
		return v
	}
	source := m.status.Sources[m.selected]
	body, hint := "", "Enter continue · Shift+Tab back · Esc cancel"
	switch m.step {
	case chooseSource:
		body = "Choose a connection source"
		for i, option := range m.status.Sources {
			line := "  " + option.Label
			if i == m.selected {
				line = components.Title("› " + option.Label)
			}
			body += "\n" + line
		}
		body += "\n\n" + m.status.providerSummary()
		hint = "↑↓ choose · Enter select · Esc cancel"
	case enterName:
		body = source.Label + "\n\nNew profile name\nUse a public name. Never enter passwords or database URLs here.\n\n" + m.name.View()
	case enterSource:
		body = source.Label + "\n"
		switch source.ID {
		case "sqlite":
			body += "Choose a local file. Only its absolute path will be saved."
		case "env":
			body += "Enter only the name of the variable that holds the database URL."
		case "secret_ref":
			body += m.status.providerSummary() + "\nEnter a public reference to a field containing the full database URL."
		}
		body += "\n\n" + m.value.View()
	case reviewProfile:
		if !m.reviewFits() {
			v.Content = "Enlarge the terminal to review the full profile.\nShift+Tab back · Esc cancel"
			return v
		}
		body = m.review()
		hint = "Ctrl+Y save · Shift+Tab back · Esc cancel"
	}
	if m.message != "" {
		body += "\n" + m.message
	}
	header := components.Title(components.Across(m.width, "lazydb  ·  Setup", fmt.Sprintf("%d / 4", m.step+1)))
	body = ansi.Wrap(body, m.width, "")
	gap := "\n\n"
	if strings.Count(body, "\n")+5 > m.height {
		gap = "\n"
	}
	v.Content = header + gap + body + gap + hint
	return v
}
