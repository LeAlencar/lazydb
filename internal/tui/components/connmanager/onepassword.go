package connmanager

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/opmeta"
	"github.com/lealencar/lazydb/internal/secretref"
)

const opProfile = "1password"

// Keep each parent list, filter and selection while exploring its children.
// An empty stack is the offline entry screen. A ref opens the final review.
type opPicker struct {
	pages          []opPage
	input, problem string
	manual         bool
	ref            secretref.Reference
	production     bool
	request        context.Context
	cancel         context.CancelFunc
}

type opPage struct {
	all, matches []opmeta.Choice
	filter       string
	row          int
}

func (l *opPage) selected() opmeta.Choice { return l.matches[l.row] }

type opResult struct {
	request context.Context
	choices []opmeta.Choice
	problem string
}

func (p *opPicker) stop() {
	if p.cancel != nil {
		p.cancel()
		p.cancel, p.request = nil, nil
	}
}

func (p *opPicker) load() tea.Cmd {
	var vault, item string
	if len(p.pages) > 0 {
		vault = p.pages[0].selected().ID
	}
	if len(p.pages) > 1 {
		item = p.pages[1].selected().ID
	}
	p.pages = append(p.pages, opPage{})
	p.problem = ""
	ctx, cancel := context.WithCancel(context.Background())
	p.request, p.cancel = ctx, cancel
	return func() tea.Msg {
		list, err := opmeta.List(ctx, vault, item)
		reply := opResult{request: ctx, choices: list}
		switch err {
		case nil:
		case context.DeadlineExceeded:
			reply.problem = "Lookup timed out"
		case opmeta.ErrMissing, opmeta.ErrTooLarge, opmeta.ErrInvalid, opmeta.ErrAmbiguous:
			reply.problem = err.Error()
		default:
			reply.problem = "Check op sign-in and access"
		}
		return reply
	}
}

func (m Model) updateOnePassword(msg tea.Msg) (Model, tea.Cmd) {
	p := m.op
	var key, text string
	switch msg := msg.(type) {
	case opResult:
		if msg.request == p.request && p.request != nil {
			p.stop()
			l := &p.pages[len(p.pages)-1]
			l.all, l.matches, p.problem = msg.choices, msg.choices, msg.problem
		}
		return m, nil
	case tea.KeyPressMsg:
		key, text = msg.String(), msg.Text
	case tea.PasteMsg:
		text = msg.Content
	default:
		return m, nil
	}
	switch key {
	case "esc", "ctrl+x":
		m.SetActive(true)
		return m, nil
	case "shift+tab":
		p.stop()
		p.problem = ""
		switch {
		case p.ref != "":
			p.ref = ""
		case len(p.pages) > 0:
			p.pages = p.pages[:len(p.pages)-1]
		case p.manual:
			p.manual = false
		default:
			m.view, m.op = viewForm, nil
			m.buildForm()
			return m, tea.Batch(m.form.Init(), m.form.NextField())
		}
		return m, nil
	case "f2":
		p.stop()
		p.pages, p.problem, p.ref = nil, "", ""
		p.manual = true
		return m, nil
	}
	if p.ref != "" {
		switch key {
		case "space":
			p.production = !p.production
		case "ctrl+y":
			c := config.Connection{Name: strings.TrimSpace(m.data.name), SecretRef: p.ref, Production: p.production}
			return m.saveForm(c, c.Validate())
		}
		return m, nil
	}
	if p.request != nil {
		return m, nil
	}
	if p.manual {
		p.editReference(key, text)
		return m, nil
	}
	if len(p.pages) == 0 {
		if key == "enter" {
			return m, p.load()
		}
		if text != "" {
			p.manual = true
			p.editReference(key, text)
		}
		return m, nil
	}
	return m, p.browse(key, text)
}

func (p *opPicker) browse(key, text string) tea.Cmd {
	l := &p.pages[len(p.pages)-1]
	switch key {
	case "up":
		l.row = max(0, l.row-1)
	case "down":
		l.row = max(0, min(len(l.matches)-1, l.row+1))
	case "enter":
		if len(l.all) == 0 {
			p.pages = p.pages[:len(p.pages)-1]
			return p.load()
		}
		if len(l.matches) > 0 {
			if len(p.pages) < 3 {
				return p.load()
			}
			p.review("op://" + p.pages[0].selected().ID + "/" + p.pages[1].selected().ID + "/" + l.selected().ID)
		}
	default:
		filter := editOPText(l.filter, key, text)
		if filter == l.filter || len(filter) > 256 || strings.Contains(filter, "://") {
			return nil
		}
		l.filter, l.row, l.matches = filter, 0, nil
		query := strings.ToLower(filter)
		for _, choice := range l.all {
			if strings.Contains(strings.ToLower(choice.Label), query) || strings.Contains(strings.ToLower(choice.ID), query) {
				l.matches = append(l.matches, choice)
			}
		}
	}
	return nil
}

func (p *opPicker) editReference(key, text string) {
	if key == "enter" {
		p.review(p.input)
		return
	}
	// Reject accidental URL pastes without echoing them.
	ref := editOPText(p.input, key, text)
	path, ok := strings.CutPrefix(ref, "op://")
	if len(ref) <= 4096 && (strings.HasPrefix("op://", ref) || ok && !strings.ContainsAny(path, ":@=")) {
		p.input, p.problem = ref, ""
	} else {
		p.problem = "Use op://vault/item/field"
	}
}

func editOPText(s, key, text string) string {
	switch key {
	case "backspace":
		_, size := utf8.DecodeLastRuneInString(s)
		return s[:len(s)-size]
	case "ctrl+u":
		return ""
	}
	if len(text) > 4096 || strings.IndexFunc(text, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return s
	}
	return s + text
}

func (p *opPicker) review(ref string) {
	r := secretref.Reference(ref)
	if !strings.HasPrefix(ref, "op://") || r.Validate() != nil {
		p.problem = "Use op://vault/item/field"
		return
	}
	p.ref, p.problem = r, ""
}
