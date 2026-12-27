// Package jsonview inspects a JSON cell without changing the source text.
package jsonview

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxBytes = 1 << 20
	maxDepth = 128
	maxNodes = 50_000
)

var (
	invalidJSON = errors.New("select a cell containing a single valid JSON value")
	simpleKey   = regexp.MustCompile(`^"[A-Za-z_][A-Za-z0-9_]*"$`)
)

type node struct {
	parent   *node
	children []*node
	label    string // $, the original quoted key, or an array index in brackets
	raw      string // source slice, including the contents of folded branches
	depth    int
	open     bool
}

// Model indexes only visible rows. Folding a branch preserves its descendants'
// expansion state and leaves the cursor on the same branch.
type Model struct {
	rows   []*node
	cursor int
	page   int
}

// New accepts one JSON value, including scalar values and JSON null.
func New(raw string) (*Model, error) {
	if len(raw) > maxBytes {
		return nil, errors.New("JSON cell exceeds 1 MiB")
	}
	if !utf8.ValidString(raw) {
		return nil, invalidJSON
	}
	p := parser{Decoder: json.NewDecoder(strings.NewReader(raw)), raw: raw}
	p.UseNumber()
	root, err := p.value(nil, "$")
	if err != nil {
		return nil, err
	}
	if strings.Trim(raw[p.InputOffset():], " \t\r\n") != "" {
		return nil, invalidJSON
	}
	root.open = len(root.children) > 0
	m := &Model{page: 1}
	m.appendVisible(root)
	return m, nil
}

type parser struct {
	*json.Decoder
	raw   string
	count int
}

// Token preserves member order and duplicate names. InputOffset includes
// intervening separators, which belong to the parent, not the copied value.
func (p *parser) value(parent *node, label string) (*node, error) {
	if p.count >= maxNodes {
		return nil, fmt.Errorf("JSON cell exceeds %d values", maxNodes)
	}
	p.count++
	start := p.InputOffset()
	token, err := p.Token()
	if err != nil {
		return nil, invalidJSON
	}
	n := &node{parent: parent, label: label}
	if parent != nil {
		n.depth = parent.depth + 1
	}
	if delim, ok := token.(json.Delim); ok {
		if n.depth >= maxDepth {
			return nil, fmt.Errorf("JSON cell exceeds %d nested containers", maxDepth)
		}
		for p.More() {
			var name string
			if delim == '{' {
				before := p.InputOffset()
				if _, err := p.Token(); err != nil {
					return nil, invalidJSON
				}
				name = strings.TrimLeft(p.raw[before:p.InputOffset()], ", \t\r\n")
			} else {
				name = "[" + strconv.Itoa(len(n.children)) + "]"
			}
			child, err := p.value(n, name)
			if err != nil {
				return nil, err
			}
			n.children = append(n.children, child)
		}
		if _, err := p.Token(); err != nil { // matching closing delimiter
			return nil, invalidJSON
		}
	}
	n.raw = strings.TrimLeft(p.raw[start:p.InputOffset()], ",: \t\r\n")
	return n, nil
}

func (n *node) path() string {
	parts := make([]string, n.depth+1)
	for ; n != nil; n = n.parent {
		part := n.label
		if part[0] == '"' {
			if simpleKey.MatchString(part) {
				part = "." + part[1:len(part)-1]
			} else {
				part = "[" + part + "]"
			}
		}
		parts[n.depth] = part
	}
	return strings.Join(parts, "")
}

func (m *Model) appendVisible(n *node) {
	m.rows = append(m.rows, n)
	if n.open {
		for _, child := range n.children {
			m.appendVisible(child)
		}
	}
}

func (m *Model) toggle(n *node) {
	if len(n.children) == 0 {
		return
	}
	n.open = !n.open
	root := m.rows[0]
	m.rows = m.rows[:0]
	m.appendVisible(root)
}

// Key handles a tree action. Only y and p request a clipboard write.
func (m *Model) Key(key string) (copyText string, copy bool) {
	n := m.rows[m.cursor]
	switch key {
	case "y":
		return n.raw, true
	case "p":
		return n.path(), true
	case "up", "k":
		m.cursor--
	case "down", "j":
		m.cursor++
	case "pgup":
		m.cursor -= m.page
	case "pgdown":
		m.cursor += m.page
	case "home", "g":
		m.cursor = 0
	case "end", "G":
		m.cursor = len(m.rows) - 1
	case "enter", "space", " ":
		m.toggle(n)
	case "right", "l":
		if n.open {
			m.cursor++
		} else {
			m.toggle(n)
		}
	case "left", "h":
		if n.open {
			m.toggle(n)
		} else if n.parent != nil {
			for m.rows[m.cursor] != n.parent {
				m.cursor--
			}
		}
	}
	m.cursor = max(0, min(m.cursor, len(m.rows)-1))
	return "", false
}
