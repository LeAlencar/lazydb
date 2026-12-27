package tableview

import (
	"crypto/sha256"
	"fmt"
	"slices"

	"github.com/lealencar/lazydb/internal/db"
)

// Keep a bounded identity in tab history, even for a view with large fields
// and no declared key. Neither row data nor display text belongs in a frame.
type recordIdentity struct {
	column string
	sum    [sha256.Size]byte
}

func (m Model) HistoryBookmark() Bookmark {
	if m.pending != nil {
		return *m.pending
	}
	view := m.Bookmark()
	g, _ := m.Record()
	if d := g.Data; d != nil && len(d.Rows) > 0 && len(d.Columns) > 0 {
		view.record = &recordIdentity{d.Columns[view.Column], recordSum(d, view.Row, m.keyColumns(d))}
	}
	return view
}

func (m Model) keyColumns(d *db.QueryResult) []int {
	var key []int
	for _, c := range m.columns {
		if c.IsPrimary {
			i := slices.Index(d.Columns, c.Name)
			if i < 0 {
				return nil
			}
			key = append(key, i)
		}
	}
	return key
}

// Use all raw fields if there is no complete primary key. Lengths and type
// flags distinguish composite values, SQL NULL and the literal text "NULL".
func recordSum(d *db.QueryResult, row int, key []int) [sha256.Size]byte {
	h := sha256.New()
	field := func(i int) {
		name, value := d.Columns[i], d.Rows[row][i]
		fmt.Fprintf(h, "%d:%s%t%t%d:", len(name), name, d.IsNull(row, i), d.IsBinary(row, i), len(value))
		h.Write([]byte(value))
	}
	if len(key) == 0 || slices.ContainsFunc(key, func(i int) bool { return d.IsNull(row, i) }) {
		for i := range d.Columns {
			field(i)
		}
	} else {
		for _, i := range key {
			field(i)
		}
	}
	return [sha256.Size]byte(h.Sum(nil))
}

// Match on the restored page, after applying any local demo filter. An
// ordinal alone can point at a different row after an insert or deletion.
func (m Model) locateRecord(view *Bookmark) bool {
	d := m.grids[TabData].Data
	view.Column = slices.Index(d.Columns, view.record.column)
	if view.Column < 0 {
		return false
	}
	key := m.keyColumns(d)
	if view.Row < len(d.Rows) && recordSum(d, view.Row, key) == view.record.sum {
		return true
	}
	for i := range d.Rows {
		if recordSum(d, i, key) == view.record.sum {
			view.Row = i
			return true
		}
	}
	return false
}
