package db

import (
	"errors"
	"slices"
)

// ChildQuery binds the selected parent row to a key returned by Incoming.
// An unusable component must never turn a composite key into a partial filter.
func ChildQuery(key ForeignKey, row *QueryResult, index int) (TableQuery, error) {
	if row == nil || index < 0 || index >= len(row.Rows) {
		return TableQuery{}, errors.New("no parent row selected")
	}
	if slices.Contains(key.Columns, "") || slices.Contains(key.References, "") {
		return TableQuery{}, errors.New("incomplete foreign key")
	}
	values := make([]string, len(key.Columns))
	for i, name := range key.Columns {
		col := slices.Index(row.Columns, name)
		if col < 0 || col >= len(row.Rows[index]) {
			return TableQuery{}, errors.New("missing parent key column")
		}
		if slices.Contains(row.Columns[col+1:], name) {
			return TableQuery{}, errors.New("ambiguous parent key column")
		}
		if row.IsNull(index, col) || row.IsBinary(index, col) {
			return TableQuery{}, errors.New("cannot follow a NULL or binary parent key")
		}
		values[i] = row.Rows[index][col]
	}
	return ParentQuery(key, values)
}
