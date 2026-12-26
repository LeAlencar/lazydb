package db

import (
	"slices"
	"testing"
)

// The same quoted composite-key fixtures run on all six engines. Include
// filters before a cursor so every dialect must number its parameters correctly.
func checkAdvancedFilters(t *testing.T, b Backend, key ForeignKey, cols []ColumnInfo) {
	t.Helper()
	ctx := t.Context()
	a, z := key.References[0], key.References[1]
	q := TableQuery{Sort: a, Desc: true, Filters: []Filter{
		{Column: a, Op: OpBetween, Values: []string{"1", "6"}},
		{Column: z, Op: OpIn, Values: []string{"1", "2", "3", "4", "5", "6"}},
		{Column: a, Op: OpAtLeast, Value: "1"},
		{Column: z, Op: OpLess, Value: "7"},
		{Column: a, Op: OpNotEqual, Value: "0"},
		{Column: z, Op: OpNotNull},
	}}
	count, err := q.Count(ctx, b, key.Schema, key.Table)
	if err != nil || count != 3 {
		t.Fatalf("filtered count %d, %v", count, err)
	}
	d, err := browserFor(b)
	if err != nil {
		t.Fatal(err)
	}
	sql, args, err := q.Preview(b, key.Schema, key.Table, cols)
	if err != nil {
		t.Fatal(err)
	}
	all, err := d.read(ctx, sql, args, 10)
	if err != nil || len(all.Rows) != count {
		t.Fatalf("preview: %+v, %v", all, err)
	}
	var cursor PageCursor
	for i, want := range all.Rows {
		rows, err := q.BrowsePage(ctx, b, key.Schema, key.Table, cols, 1, i, cursor)
		if err != nil || len(rows.Rows) != 1 || !slices.Equal(rows.Rows[0], want) || rows.Truncated != (i+1 < count) {
			t.Fatalf("filtered page %d: %+v, expected %v, %v", i, rows, want, err)
		}
		cursor = q.Cursor(cols, rows, false)
	}
	// The fixtures have numeric keys. Check text pattern escaping with the
	// same driver against two bound strings, without relying on text casts.
	from := ""
	if d.driver == "oracle" {
		from = " FROM DUAL"
	}
	stmt := "SELECT 1" + from + " WHERE " + d.bind(1) + " LIKE " + d.bind(2) + " ESCAPE '!'"
	for input, expected := range map[string]int{"x%_![a]y": 1, "xy!ay": 0} {
		r, err := d.read(ctx, stmt, []any{input, d.containsPattern("%_![a]")}, 1)
		if err != nil || len(r.Rows) != expected {
			t.Fatalf("literal contains on %s: %+v, %v", b.Driver(), r, err)
		}
	}
}

func TestFilterLiteralValues(t *testing.T) {
	ctx := t.Context()
	b, err := Open(ctx, sqliteFixture(t), false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, stmt := range []string{
		`CREATE TABLE samples (id INTEGER PRIMARY KEY, "odd""name" TEXT)`,
		`INSERT INTO samples VALUES (1,NULL),(2,''),(3,'NULL'),(4,'O''Brien'),(5,'雪%_![a]'),(6,'雪xy!a')`,
	} {
		if _, err := b.ExecuteQuery(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	cols, err := b.DescribeTable(ctx, "main", "samples")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		filter Filter
		want   []string
	}{
		{Filter{Null: true}, []string{"1"}},
		{Filter{Op: OpNotNull}, []string{"2", "3", "4", "5", "6"}},
		{Filter{Op: OpContains, Value: ""}, []string{"2", "3", "4", "5", "6"}},
		{Filter{Op: OpContains, Value: "%_![a]"}, []string{"5"}},
		{Filter{Op: OpContains, Value: "'B"}, []string{"4"}},
		{Filter{Op: OpIn, Values: []string{"", "NULL", "O'Brien", "a') OR 1=1 --"}}, []string{"2", "3", "4"}},
		{Filter{Op: OpBetween, Values: []string{"NULL", "O'Brien"}}, []string{"3", "4"}},
		{Filter{Op: OpGreater, Value: "O'Brien"}, []string{"5", "6"}},
		{Filter{Op: OpAtMost, Value: "NULL"}, []string{"2", "3"}},
	} {
		tc.filter.Column = `odd"name`
		q := TableQuery{Filters: []Filter{tc.filter}}
		n, err := q.Count(ctx, b, "main", "samples")
		if err != nil || n != len(tc.want) {
			t.Fatalf("count %+v: %d, %v", tc.filter, n, err)
		}
		rows, err := q.Page(ctx, b, "main", "samples", cols, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, row := range rows.Rows {
			got = append(got, row[0])
		}
		if !slices.Equal(got, tc.want) {
			t.Fatalf("filter %+v: got %v, want %v", tc.filter, got, tc.want)
		}
	}
}

func TestFilterRejectsInvalidOperandsAndOperators(t *testing.T) {
	b := &sqliteBackend{} // no DB access, even for count
	cols := []ColumnInfo{{Name: "id"}}
	for _, f := range []Filter{
		{Op: OpBetween, Values: []string{"1"}},
		{Op: OpBetween, Values: []string{"1", "2", "3"}},
		{Op: OpIn},
		{Op: "= 1 OR 1=1 --"},
	} {
		f.Column = "id"
		q := TableQuery{Filters: []Filter{f}}
		if _, err := q.Count(t.Context(), b, "main", "test"); err == nil {
			t.Fatalf("count accepted %+v", f)
		}
		if _, err := q.Page(t.Context(), b, "main", "test", cols, 10, 0); err == nil {
			t.Fatalf("page accepted %+v", f)
		}
		if _, _, err := q.Preview(b, "main", "test", cols); err == nil {
			t.Fatalf("preview accepted %+v", f)
		}
	}
}
