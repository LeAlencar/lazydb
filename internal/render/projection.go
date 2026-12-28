package render

import "slices"

// Column is a slot in the user's order. Index always refers to the original
// result, including when two expressions have identical labels.
type Column struct {
	Index  int
	Hidden bool
	Width  int // requested terminal cells, zero for automatic sizing
}

// BoundColumnWidth leaves room for a wide character and an ellipsis. The
// viewport can temporarily clip a request without changing the saved width.
func BoundColumnWidth(width int) int { return max(3, min(width, 120)) }

// Projection is immutable so navigation bookmarks can share it without
// retaining rows. A nil projection is the original order with all fields shown.
type Projection struct {
	names             []string
	order             []Column
	visible, position []int
	widths            []int
}

func (g Grid) Projection() *Projection { return g.projection }

// Snapshot is used only when a bookmark needs remapping to changed headers.
func (p *Projection) Snapshot() ([]string, []Column) {
	return slices.Clone(p.names), slices.Clone(p.order)
}

// SetProjection restores a bookmark only if the source schema still matches.
func (g *Grid) SetProjection(p *Projection) {
	if p != nil && (g.Data == nil || !slices.Equal(p.names, g.Data.Columns)) {
		p = nil
	}
	g.projection = p
}

// ColumnOrder returns an editable copy, including hidden columns in place.
func (g Grid) ColumnOrder() []Column {
	if g.projection != nil {
		return slices.Clone(g.projection.order)
	}
	order := make([]Column, len(g.widths))
	for i := range order {
		order[i].Index = i
	}
	return order
}

// Arrange changes only the interactive viewport. Index both directions once
// so moving the cursor and repainting never need to scan for a column name.
func (g *Grid) Arrange(order []Column) {
	n := len(g.widths)
	if n == 0 || len(order) != n {
		return
	}
	const unseen = -2
	p := &Projection{position: make([]int, n), order: slices.Clone(order)}
	for c := range p.position {
		p.position[c] = unseen
	}
	original := true
	for i, slot := range order {
		c := slot.Index
		if c < 0 || c >= n || p.position[c] != unseen {
			return
		}
		if slot.Width != 0 {
			if p.widths == nil {
				p.widths = make([]int, n)
			}
			p.widths[c] = BoundColumnWidth(slot.Width)
			p.order[i].Width = p.widths[c]
		}
		original = original && i == c && !slot.Hidden && slot.Width == 0
		p.position[c] = -1
		if !slot.Hidden {
			p.position[c] = len(p.visible)
			p.visible = append(p.visible, c)
		}
	}
	if len(p.visible) == 0 {
		return
	}
	if original {
		g.projection = nil
		return
	}
	p.names = slices.Clone(g.Data.Columns)
	g.projection = p
}

func (g Grid) fixedWidth(col int) int {
	if g.projection != nil && g.projection.widths != nil {
		return g.projection.widths[col]
	}
	return 0
}

// Resize from the actual width, including automatic padding and clipping.
// A hidden field has no viewport slot, so use its measured width instead.
func (g Grid) ColumnWidth(width, col int) int {
	v := g.viewport(width, 1, 0, col)
	if i := slices.Index(v.columns, col); i >= 0 {
		return v.widths[i]
	}
	return g.columnWidth(col)
}

func (g Grid) ColumnCount() int {
	if g.projection != nil {
		return len(g.projection.visible)
	}
	return len(g.widths)
}

// ColumnPosition is the zero-based position before pinning, or -1 if hidden.
func (g Grid) ColumnPosition(col int) int {
	if col < 0 || col >= len(g.widths) {
		return -1
	}
	if g.projection != nil {
		return g.projection.position[col]
	}
	return col
}

// SourceColumn maps a visible position in F7 order to its original index.
func (g Grid) SourceColumn(pos int) int {
	if g.projection != nil {
		return g.projection.visible[pos]
	}
	return pos
}

func (g Grid) Pinned() int { return g.pinned }
