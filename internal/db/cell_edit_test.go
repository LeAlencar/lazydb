package db

import "testing"

func TestCellEditLocate(t *testing.T) {
	edit := CellEdit{key: map[string]string{"tenant": "A\n", "ID": "2"}, column: "Note"}
	fixture := func() (*QueryResult, []ColumnInfo) {
		columns := []ColumnInfo{{Name: "tenant", IsPrimary: true}, {Name: "ID", IsPrimary: true}, {Name: "Note"}}
		return &QueryResult{
			Columns: []string{"Note", "ID", "tenant"},
			Rows:    [][]string{{"", "2", "A↵"}, {"", "2", "A\n"}},
			Nulls:   [][]bool{{true, false, false}, {true, false, false}},
		}, columns
	}
	if row, col, ok := edit.Locate(fixture()); !ok || row != 1 || col != 0 {
		t.Fatal("did not resolve the raw key and reordered NULL cell")
	}
	for _, test := range []struct {
		name   string
		change func(*QueryResult, []ColumnInfo)
	}{
		{"missing row", func(p *QueryResult, _ []ColumnInfo) { p.Rows = p.Rows[:1] }},
		{"ambiguous row", func(p *QueryResult, _ []ColumnInfo) { p.Rows[0] = p.Rows[1] }},
		{"hidden source field", func(p *QueryResult, _ []ColumnInfo) { p.Columns = p.Columns[:2] }},
		{"renamed field", func(p *QueryResult, _ []ColumnInfo) { p.Columns[0] = "note" }},
		{"ambiguous field", func(p *QueryResult, _ []ColumnInfo) { p.Columns = append(p.Columns, "Note") }},
		{"changed key", func(_ *QueryResult, c []ColumnInfo) { c[1].IsPrimary = false }},
		{"NULL key", func(p *QueryResult, _ []ColumnInfo) { p.Nulls[1][1] = true }},
		{"binary key", func(p *QueryResult, _ []ColumnInfo) { p.binary = [][]binaryEncoding{nil, {0, rawBytes}} }},
		{"empty string", func(p *QueryResult, _ []ColumnInfo) { p.Nulls[1][0] = false }},
	} {
		t.Run(test.name, func(t *testing.T) {
			page, columns := fixture()
			test.change(page, columns)
			if _, _, ok := edit.Locate(page, columns); ok {
				t.Fatal("confirmed an unverified cell")
			}
		})
	}
}
