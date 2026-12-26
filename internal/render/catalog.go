package render

import (
	"strings"

	"github.com/lealencar/lazydb/internal/db"
)

func yesNo(v bool) string {
	if v {
		return "YES"
	}
	return "NO"
}

func Columns(columns []db.ColumnInfo) *db.QueryResult {
	r := &db.QueryResult{Columns: []string{"Column", "Type", "Nullable", "Key", "Default"}}
	for _, c := range columns {
		key, def := "·", c.Default
		if c.IsPrimary {
			key = "PK"
		}
		if def == "" {
			def = "·"
		}
		r.Rows = append(r.Rows, []string{c.Name, c.DataType, yesNo(c.IsNullable), key, def})
	}
	return r
}

func Indexes(indexes []db.IndexInfo) *db.QueryResult {
	r := &db.QueryResult{Columns: []string{"Index Name", "Columns", "Unique"}}
	for _, idx := range indexes {
		r.Rows = append(r.Rows, []string{idx.Name, strings.Join(idx.Columns, ", "), yesNo(idx.IsUnique)})
	}
	return r
}

func ForeignKeys(keys []db.ForeignKey) *db.QueryResult {
	r := &db.QueryResult{Columns: []string{"Foreign key", "Columns", "References"}}
	for _, key := range keys {
		target := key.Schema + "." + key.Table + " (" + strings.Join(key.References, ", ") + ")"
		r.Rows = append(r.Rows, []string{key.Name, strings.Join(key.Columns, ", "), target})
	}
	return r
}
