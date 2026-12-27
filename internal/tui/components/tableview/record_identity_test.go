package tableview

import (
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestHistoryMatchesCompositeRecord(t *testing.T) {
	m := setupModel()
	m.SetStructure([]db.ColumnInfo{{Name: "tenant", IsPrimary: true}, {Name: "id", IsPrimary: true}, {Name: "label"}})
	m.SetData(&db.QueryResult{
		Columns: []string{"id", "label", "tenant"},
		Rows:    [][]string{{"3", "other", "12"}, {"23", "before", "1"}},
	})
	m.ColumnGrid().SetCursor(1, 1)
	view := m.HistoryBookmark()
	m.SetData(&db.QueryResult{
		Columns: []string{"id", "tenant", "label"},
		Rows:    [][]string{{"23", "1", "after"}, {"3", "12", "other"}, {"23", "2", "other"}},
	})
	if !m.Restore(view, nil) {
		t.Fatal("lost a composite key after the record moved")
	}
	if row, col := m.ColumnGrid().Cursor(); row != 0 || col != 2 {
		t.Fatal("failed to recover the original record and column")
	}
	m.SetData(&db.QueryResult{Columns: []string{"id", "tenant", "label"}, Rows: [][]string{{"3", "12", "other"}, {"23", "2", "other"}}})
	if m.Restore(view, nil) {
		t.Fatal("returned to a different record")
	}
}

func TestHistoryWithoutPrimaryKey(t *testing.T) {
	m := setupModel()
	m.SetData(&db.QueryResult{Columns: []string{"label"}, Rows: [][]string{{""}}, Nulls: [][]bool{{true}}})
	view := m.HistoryBookmark()
	m.SetData(&db.QueryResult{Columns: []string{"label"}, Rows: [][]string{{""}, {"NULL"}}})
	if m.Restore(view, nil) {
		t.Fatal("confused a NULL with an empty string or literal text")
	}
}
