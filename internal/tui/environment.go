package tui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/rivo/uniseg"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/plan"
)

type environmentStep int

const (
	envFrom environmentStep = iota
	envTo
	envProfiles
	envSchema
	envKeys
	envReview
	envResults
)

type environmentReview struct {
	step           environmentStep
	req            environmentRequest
	production     [2]bool
	cancel         context.CancelFunc
	schema         catalog.SchemaDiff
	result         resultComparison
	counts         [2]int
	cursor, offset int
	detail         []string
	input          [2]string
	field          int
}

func (m *Model) openEnvironment() {
	if len(m.cfg.Connections) < 2 {
		m.notify("Compare environments", "Add two saved profiles first.")
		return
	}
	m.environments = &environmentReview{}
	m.drag = noDivider
}

func (w *workspace) closeEnvironment() {
	if p := w.environments; p != nil && p.cancel != nil {
		p.cancel()
	}
	w.environments = nil
}

func (p *environmentReview) explain(lines ...string) {
	p.detail, p.offset = lines, 0
}

func (m *Model) environmentInput(msg tea.Msg) tea.Cmd {
	p := m.environments
	var key, text string
	switch v := msg.(type) {
	case tea.KeyPressMsg:
		key, text = v.String(), v.Text
	case tea.PasteMsg:
		text = v.Content
	default:
		return nil
	}
	if key == "ctrl+k" || key == "ctrl+x" {
		m.closeEnvironment()
		return nil
	}
	if p.cancel != nil {
		if key == "esc" {
			m.closeEnvironment()
		}
		return nil
	}
	if p.detail != nil {
		if key == "esc" || key == "enter" || key == "backspace" {
			p.detail, p.offset = nil, 0
		} else {
			m.scrollEnvironment(key, p.detail)
		}
		return nil
	}
	if key == "esc" || key == "backspace" && p.step != envKeys {
		p.offset = 0
		switch p.step {
		case envFrom:
			m.closeEnvironment()
		case envTo, envProfiles:
			p.step--
			i := int(p.step)
			p.cursor, _ = m.cfg.Find(p.req.profiles[i].Name)
			p.cursor = max(0, p.cursor)
			p.req.profiles[i] = config.Connection{}
		case envSchema:
			// Discard all approvals and sampled data on a profile switch.
			m.openEnvironment()
		case envKeys:
			p.step = envSchema
		case envReview:
			p.step = envKeys
		case envResults:
			p.step, p.result = envSchema, resultComparison{}
		}
		return nil
	}
	switch p.step {
	case envFrom, envTo:
		if key != "enter" {
			p.cursor = planMove(key, p.cursor, m.environmentPage(), len(m.cfg.Connections)-1)
			return nil
		}
		c := m.cfg.Connections[p.cursor]
		if _, err := m.cfg.Find(c.Name); err != nil || c.Validate() != nil {
			p.explain("Choose a valid, unambiguous saved profile.")
			return nil
		}
		if c.Name == p.req.profiles[0].Name {
			p.explain("Choose a different profile.")
			return nil
		}
		i := int(p.step)
		p.req.profiles[i], p.production[i] = c, c.Production
		p.step++
		p.cursor = (p.cursor + 1) % len(m.cfg.Connections)
	case envProfiles:
		if key == "enter" {
			return m.readEnvironments()
		}
		m.scrollEnvironment(key, p.catalogLines())
	case envSchema:
		switch key {
		case "enter":
			p.explain(p.schemaDetail()...)
		case "d":
			sql := m.queryeditor.SQL()
			for _, t := range p.req.targets {
				if len(sql) > 64<<10 || !plan.IsQuery(sql, t.driver) {
					p.explain("Use one read-only SELECT or VALUES query in the active SQL draft (up to 64 KiB).")
					return nil
				}
			}
			p.req.sql, p.step, p.field = sql, envKeys, 0
		default:
			p.cursor = planMove(key, p.cursor, m.environmentPage()-1, p.schemaCount()-1)
		}
	case envKeys:
		p.editKeys(key, text)
	case envReview:
		if key == "ctrl+y" && m.width >= 32 && m.height >= 12 && p.offset+m.environmentPage() >= len(m.environmentLines(p.reviewLines())) {
			return m.readEnvironments()
		}
		m.scrollEnvironment(key, p.reviewLines())
	case envResults:
		p.resultKey(key, m.environmentPage())
	}
	return nil
}

func (p *environmentReview) editKeys(key, text string) {
	s := &p.input[p.field]
	switch key {
	case "tab", "shift+tab":
		p.field = 1 - p.field
	case "ctrl+u":
		*s = ""
	case "backspace":
		last := 0
		for g := uniseg.NewGraphemes(*s); g.Next(); {
			last, _ = g.Positions()
		}
		*s = (*s)[:last]
	case "enter":
		var keys []string
		for label := range strings.SplitSeq(p.input[0], ",") {
			name := strings.TrimSpace(label)
			if name == "" || len(name) > export.DisplayMaxLabelBytes || slices.Contains(keys, name) || len(keys) >= export.DisplayMaxColumns {
				p.explain("Supply distinct, nonempty key labels separated by commas.")
				return
			}
			keys = append(keys, name)
		}
		var mask export.Mask
		if p.input[1] != "" {
			var err error
			mask, err = export.ParseMask([]string{p.input[1]})
			if err != nil {
				p.explain("Supply comma-separated mask labels or leave blank.")
				return
			}
		}
		p.req.keys, p.req.mask = keys, mask
		p.step, p.offset = envReview, 0
	default:
		if !utf8.ValidString(text) || strings.IndexFunc(text, unicode.IsControl) >= 0 || len(text)+len(*s) > 64<<10 {
			p.explain("Use a single line up to 64 KiB.")
			return
		}
		*s += text
	}
}

func (p *environmentReview) resultKey(key string, page int) {
	r := &p.result
	if len(r.rows) == 0 {
		return
	}
	switch key {
	case "home", "g":
		r.selectChange(0)
	case "end", "G":
		r.selectChange(len(r.rows) - 1)
	case "left", "h":
		r.selectChange(r.row - 1)
	case "right", "l":
		r.selectChange(r.row + 1)
	case "enter":
		row := r.rows[r.row]
		p.explain(fmt.Sprintf("%s · %s", row.kind, strconv.Quote(r.diff.Columns[r.field])),
			"From  "+comparisonValue(row.Before, r.field, r.diff.BeforeTruncated, 0),
			"To    "+comparisonValue(row.After, r.field, r.diff.AfterTruncated, 0))
	default:
		r.field = planMove(key, r.field, max(1, page-4), len(r.keys)-1)
	}
}
