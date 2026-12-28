package export

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
)

const redacted = "[REDACTED]"

// Mask selects whole columns by their output labels. An empty mask leaves
// the result untouched. Parse user-supplied lists with ParseMask.
type Mask struct {
	names     []string
	suggested bool
}

// SelectorCount counts requested labels, including repeats, before column matching.
func (m Mask) SelectorCount() int { return len(m.names) }

// Labels returns a copy of all effective selectors for operator review.
func (m Mask) Labels() []string { return slices.Clone(m.names) }

// WithRequired adds validated profile labels without changing the original
// mask. Match still requires every label from both sources.
func (m Mask) WithRequired(labels []string) Mask {
	if len(labels) == 0 {
		return m
	}
	m.names = slices.Concat(m.names, labels)
	return m
}

func ParseMask(lists []string) (Mask, error) {
	var m Mask
	for _, list := range lists {
		for name := range strings.SplitSeq(list, ",") {
			name = strings.TrimSpace(name)
			if name == "" || !utf8.ValidString(name) {
				return Mask{}, errors.New("--mask requires comma-separated, nonempty column labels")
			}
			m.names = append(m.names, name)
		}
	}
	return m, nil
}

// Match validates every selector, even for zero rows. Match all occurrences
// so a JOIN cannot expose a second column returned under the same name.
func (m Mask) Match(columns []string) ([]bool, error) {
	hide := make([]bool, len(columns))
	for i, name := range m.names {
		found := false
		for j, label := range columns {
			if strings.EqualFold(name, strings.TrimSpace(label)) {
				hide[j] = true
				found = true
			}
		}
		if !found {
			return nil, errcode.InvalidInput.Wrap(fmt.Errorf("mask entry %d did not match any output column", i+1))
		}
	}
	if m.suggested {
		for i, label := range columns {
			hide[i] = hide[i] || MaskReason(label) != ""
		}
	}
	return hide, nil
}

func (m Mask) empty() bool { return len(m.names) == 0 && !m.suggested }

// Apply keeps the database or caller's batch unchanged.
func (m Mask) Apply(src *db.QueryResult) (*db.QueryResult, error) {
	if m.empty() {
		return src, nil
	}
	if src == nil {
		return nil, errors.New("no result to mask")
	}
	hide, err := m.Match(src.Columns)
	if err != nil {
		return nil, err
	}
	return applyMask(src, hide)
}

func applyMask(src *db.QueryResult, hide []bool) (*db.QueryResult, error) {
	out := *src
	out.ClearBinaryColumns(hide)
	out.Numeric = slices.Clone(src.Numeric)
	for i, selected := range hide {
		if selected && i < len(out.Numeric) {
			out.Numeric[i] = false
		}
	}
	out.Rows = make([][]string, len(src.Rows))
	for i, row := range src.Rows {
		if len(row) != len(hide) {
			return nil, errors.New("cannot mask an inconsistent row")
		}
		cells := slices.Clone(row)
		for j, selected := range hide {
			if !selected {
				continue
			}
			if src.IsNull(i, j) {
				cells[j] = ""
			} else {
				cells[j] = redacted
			}
		}
		out.Rows[i] = cells
	}
	return &out, nil
}
