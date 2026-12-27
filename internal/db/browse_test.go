package db

import (
	"slices"
	"testing"
)

func checkParentPage(t *testing.T, b Backend, key ForeignKey, values []string) {
	t.Helper()
	ctx := t.Context()
	v, err := ParentQuery(key, values)
	if err != nil {
		t.Fatal(err)
	}
	columns, err := b.DescribeTable(ctx, key.Schema, key.Table)
	if err != nil {
		t.Fatal(err)
	}
	checkKeysetPages(t, b, key.Schema, key.Table, columns)
	checkQueryPages(t, b, key.Schema, key.Table, columns)
	checkAdvancedFilters(t, b, key, columns)
	v.Sort, v.Desc = key.References[0], true
	count, err := v.Count(ctx, b, key.Schema, key.Table)
	if err != nil || count != 1 {
		t.Fatalf("parent count %d %v", count, err)
	}
	result, err := v.Page(ctx, b, key.Schema, key.Table, columns, 1, 0)
	if err != nil || len(result.Rows) != 1 {
		t.Fatalf("missing parent row %v", err)
	}
	for i, f := range v.Filters {
		col := slices.Index(result.Columns, f.Column)
		if col < 0 || result.IsNull(0, col) || result.Rows[0][col] != values[i] {
			t.Fatal("missing or incorrect parent key")
		}
	}
	checkTableRead(t, b, key.Schema, key.Table, columns, v)
	checkIncomingPage(t, b, key, result, values)
	next, err := v.Page(ctx, b, key.Schema, key.Table, columns, 1, 1)
	if err != nil || len(next.Rows) != 0 {
		t.Fatalf("filter applied after paging %v", err)
	}
}

func TestTableQuery(t *testing.T) {
	ctx := t.Context()
	b, err := Open(ctx, DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	cols, err := b.DescribeTable(ctx, "main", "orders")
	if err != nil {
		t.Fatal(err)
	}
	v := TableQuery{Filters: []Filter{{Column: "status", Value: "paid"}}, Sort: "total", Desc: true}
	count, err := v.Count(ctx, b, "main", "orders")
	if err != nil || count != 4 {
		t.Fatal(count, err)
	}
	for page, id := range []string{"102", "106", "101", "104"} {
		r, err := v.Page(ctx, b, "main", "orders", cols, 1, page)
		if err != nil || len(r.Rows) != 1 || r.Rows[0][0] != id {
			t.Fatal(r, err)
		}
	}
	v.Filters[0].Value = "O'Brien"
	if n, err := v.Count(ctx, b, "main", "orders"); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	v.Filters[0].Null = true
	if n, err := v.Count(ctx, b, "main", "orders"); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	v.Sort = "missing"
	if _, err := v.Page(ctx, b, "main", "orders", cols, 1, 0); err == nil {
		t.Fatal("missing column accepted")
	}
	if _, err := ParentQuery(ForeignKey{}, nil); err == nil {
		t.Fatal("unbound parent permitted")
	}
}

func TestFilterPreservesQuotesAndNulls(t *testing.T) {
	ctx := t.Context()
	b, err := Open(ctx, sqliteFixture(t), false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, sql := range []string{
		`CREATE TABLE vals(id INTEGER PRIMARY KEY, "a""b" TEXT)`,
		`INSERT INTO vals VALUES (1,NULL), (2,'NULL'), (3,''), (4,'O''Brien')`,
	} {
		if _, err := b.ExecuteQuery(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	cols, err := b.DescribeTable(ctx, "main", "vals")
	if err != nil {
		t.Fatal(err)
	}
	for id, f := range map[string]Filter{
		"1": {Null: true}, "2": {Value: "NULL"}, "3": {Value: ""}, "4": {Value: "O'Brien"},
	} {
		f.Column = `a"b`
		q := TableQuery{Filters: []Filter{f}, Sort: f.Column}
		rows, err := q.Page(ctx, b, "main", "vals", cols, 10, 0)
		if err != nil || len(rows.Rows) != 1 || rows.Rows[0][0] != id {
			t.Fatalf("filter %+v returned %+v, %v", f, rows, err)
		}
	}
}
