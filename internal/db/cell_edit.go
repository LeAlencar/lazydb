package db

import "slices"

// CellEdit retains only the raw key, column and read-back value of one edit.
type CellEdit struct {
	key    map[string]string
	column string
	value  *string
}

// Locate resolves an edit once against the refreshed table page. A changed
// key definition, ambiguous match or subsequent write invalidates the cue.
func (edit *CellEdit) Locate(page *QueryResult, columns []ColumnInfo) (row, col int, ok bool) {
	if page == nil || len(edit.key) == 0 {
		return 0, 0, false
	}
	row, col = -1, -1
	keys := make(map[int]string, len(edit.key))
	for _, c := range columns {
		if !c.IsPrimary && c.Name != edit.column {
			continue
		}
		i := slices.Index(page.Columns, c.Name)
		if i < 0 || slices.Contains(page.Columns[i+1:], c.Name) {
			return 0, 0, false
		}
		if c.IsPrimary {
			value, found := edit.key[c.Name]
			if !found {
				return 0, 0, false
			}
			keys[i] = value
		} else {
			col = i
		}
	}
	if col < 0 || len(keys) != len(edit.key) {
		return 0, 0, false
	}
rows:
	for r, values := range page.Rows {
		for i, key := range keys {
			if i >= len(values) || page.IsNull(r, i) || page.IsBinary(r, i) || values[i] != key {
				continue rows
			}
		}
		if row >= 0 || col >= len(values) || page.IsBinary(r, col) || page.IsNull(r, col) != (edit.value == nil) ||
			edit.value != nil && values[col] != *edit.value {
			return 0, 0, false
		}
		row = r
	}
	return row, col, row >= 0
}
