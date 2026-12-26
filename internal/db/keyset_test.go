package db

import (
	"database/sql"
	"reflect"
	"slices"
	"testing"
)

// The integration fixtures have a two-column integer key, three rows and
// quoted names. A large nominal offset makes any unintended fallback visible.
func checkKeysetPages(t *testing.T, b Backend, schema, table string, cols []ColumnInfo) {
	t.Helper()
	ctx := t.Context()
	for _, q := range []TableQuery{{}, {Sort: cols[0].Name, Desc: true}} {
		first, err := q.BrowsePage(ctx, b, schema, table, cols, 2, 0, PageCursor{})
		if err != nil || len(first.Rows) != 2 || !first.Truncated {
			t.Fatalf("first page: %+v %v", first, err)
		}
		last, err := q.BrowsePage(ctx, b, schema, table, cols, 2, 10000, q.Cursor(cols, first, false))
		if err != nil || len(last.Rows) != 1 || last.Truncated || slices.Equal(last.Rows[0], first.Rows[0]) || slices.Equal(last.Rows[0], first.Rows[1]) {
			t.Fatalf("last page: %+v %v", last, err)
		}
		again, err := q.BrowsePage(ctx, b, schema, table, cols, 2, 10000, q.Cursor(cols, last, true))
		if err != nil || !again.Truncated || !reflect.DeepEqual(again.Rows, first.Rows) || !reflect.DeepEqual(again.Nulls, first.Nulls) {
			t.Fatalf("backward page: %+v, want %+v, %v", again, first, err)
		}
		// An equality filter before the cursor shifts the driver bind indices.
		q.Filters = []Filter{{Column: cols[0].Name, Value: first.Rows[0][0]}}
		one, err := q.BrowsePage(ctx, b, schema, table, cols, 1, 0, PageCursor{})
		if err != nil || len(one.Rows) != 1 {
			t.Fatalf("filtered page: %+v %v", one, err)
		}
		next, err := q.BrowsePage(ctx, b, schema, table, cols, 1, 1, q.Cursor(cols, one, false))
		if err != nil || (len(next.Rows) > 0) != one.Truncated || next.Truncated {
			t.Fatalf("filtered next: %+v %v", next, err)
		}
	}
}

func TestKeysetAndOffsetPaging(t *testing.T) {
	ctx := t.Context()
	b, err := Open(ctx, sqliteFixture(t), false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, stmt := range []string{
		`CREATE TABLE items(part INTEGER NOT NULL, id TEXT NOT NULL, tag TEXT, note TEXT, PRIMARY KEY(part,id)) WITHOUT ROWID`,
		`INSERT INTO items VALUES (1,'a','seen',NULL),(1,'b''雪','seen',NULL),(1,'c','ignored','no'),(1,'d','seen','ok'),(2,'a','seen',NULL),(2,'b','seen','yes'),(3,'b','seen',NULL)`,
	} {
		if _, err := b.ExecuteQuery(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	cols, err := b.DescribeTable(ctx, "main", "items")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []TableQuery{{}, {Sort: "id", Desc: true}, {Sort: "tag"}} {
		q.Filters = []Filter{{Column: "tag", Value: "seen"}}
		whole, err := q.Page(ctx, b, "main", "items", cols, 10, 0)
		if err != nil || len(whole.Rows) != 6 {
			t.Fatal(whole, err)
		}
		var cursor PageCursor
		for step, page := range []int{0, 1, 2, 1, 0} {
			rows, err := q.BrowsePage(ctx, b, "main", "items", cols, 2, page, cursor)
			i := page * 2
			if err != nil || !reflect.DeepEqual(rows.Rows, whole.Rows[i:i+2]) || !reflect.DeepEqual(rows.Nulls, whole.Nulls[i:i+2]) || rows.Truncated != (page < 2) {
				t.Fatalf("order %q page %d: %+v, expected %+v, err %v", q.Sort, page, rows, whole.Rows[i:i+2], err)
			}
			cursor = q.Cursor(cols, rows, step >= 2)
			if (len(cursor.keys) == 0) != (q.Sort == "tag") {
				t.Fatalf("unexpected fallback for %q", q.Sort)
			}
		}
	}
	// A deleted row before the boundary must not shift the next page.
	q := TableQuery{}
	first, err := q.BrowsePage(ctx, b, "main", "items", cols, 2, 0, PageCursor{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ExecuteQuery(ctx, `DELETE FROM items WHERE part=1 AND id='a'`); err != nil {
		t.Fatal(err)
	}
	second, err := q.BrowsePage(ctx, b, "main", "items", cols, 2, 1, q.Cursor(cols, first, false))
	if err != nil || len(second.Rows) != 2 || second.Rows[0][1] != "c" {
		t.Fatalf("row skipped after delete: %+v, %v", second, err)
	}
}

// Compare the same 200-row request at the end of a 100,000-row table.
// The cursor is the boundary already held by the browser after page 499.
func BenchmarkDeepPage(b *testing.B) {
	pool, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer pool.Close()
	pool.SetMaxOpenConns(1)
	if _, err := pool.ExecContext(b.Context(), `
		CREATE TABLE items (id INTEGER PRIMARY KEY);
		WITH RECURSIVE seq(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM seq WHERE i<100000)
		INSERT INTO items SELECT i FROM seq;`); err != nil {
		b.Fatal(err)
	}
	conn := &sqliteBackend{db: pool}
	cols, err := conn.DescribeTable(b.Context(), "main", "items")
	if err != nil {
		b.Fatal(err)
	}
	q := TableQuery{}
	anchor := q.Cursor(cols, &QueryResult{Columns: []string{"id"}, Rows: [][]string{{"99800"}}}, false)
	for _, tc := range []struct {
		name   string
		cursor PageCursor
	}{{"offset", PageCursor{}}, {"keyset", anchor}} {
		b.Run(tc.name, func(b *testing.B) {
			for b.Loop() {
				rows, err := q.BrowsePage(b.Context(), conn, "main", "items", cols, 200, 499, tc.cursor)
				if err != nil || len(rows.Rows) != 200 || rows.Rows[0][0] != "99801" {
					b.Fatal("incorrect page", err)
				}
			}
		})
	}
}

func TestKeysetRequiresCompleteStableOrder(t *testing.T) {
	q := TableQuery{}
	col := ColumnInfo{Name: "id", DataType: "INTEGER", IsPrimary: true}
	data := &QueryResult{Columns: []string{"id"}, Rows: [][]string{{"1"}}}
	cursor := q.Cursor([]ColumnInfo{col}, data, false)
	for _, invalid := range []ColumnInfo{
		{Name: "id", DataType: "INTEGER"},
		{Name: "id", DataType: "INTEGER", IsPrimary: true, IsNullable: true},
		{Name: "id", DataType: "BLOB", IsPrimary: true},
		{Name: "other", DataType: "INTEGER", IsPrimary: true},
	} {
		columns := []ColumnInfo{invalid}
		if len(q.Cursor(columns, data, false).keys) != 0 || cursor.matches([]orderColumn{{info: invalid}}) {
			t.Fatalf("accepted stale or unsupported key %+v", invalid)
		}
	}
	data.Nulls = [][]bool{{true}}
	if len(q.Cursor([]ColumnInfo{col}, data, false).keys) > 0 {
		t.Fatal("accepted NULL boundary")
	}
}

func TestKeysetFallsBackAtDynamicBlob(t *testing.T) {
	ctx := t.Context()
	b, err := Open(ctx, sqliteFixture(t), false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, stmt := range []string{
		"CREATE TABLE mixed (id TEXT PRIMARY KEY NOT NULL, payload TEXT)",
		"INSERT INTO mixed VALUES ('A','text'),(x'41',x'42'),(x'ff','binary')",
	} {
		if _, err := b.ExecuteQuery(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	cols, err := b.DescribeTable(ctx, "main", "mixed")
	if err != nil {
		t.Fatal(err)
	}
	q := TableQuery{}
	first, err := q.BrowsePage(ctx, b, "main", "mixed", cols, 2, 0, PageCursor{})
	if err != nil || len(first.Rows) != 2 || first.IsBinary(0, 0) || !first.IsBinary(1, 0) || !first.IsBinary(1, 1) {
		t.Fatal("TEXT and BLOB cells were not distinguished", first, err)
	}
	cursor := q.Cursor(cols, first, false)
	if len(cursor.keys) != 0 {
		t.Fatal("rebound BLOB as a text key")
	}
	last, err := q.BrowsePage(ctx, b, "main", "mixed", cols, 2, 1, cursor)
	if err != nil || len(last.Rows) != 1 || last.Rows[0][0] != "0xff" || !last.IsBinary(0, 0) {
		t.Fatal(last, err)
	}
}

func TestKeysetReverseKeepsBinaryMetadata(t *testing.T) {
	ctx := t.Context()
	b, err := Open(ctx, sqliteFixture(t), false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, stmt := range []string{
		"CREATE TABLE mixed (id INTEGER PRIMARY KEY, payload TEXT)",
		"INSERT INTO mixed VALUES (1,'text'),(2,x'42'),(3,'end')",
	} {
		if _, err := b.ExecuteQuery(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	cols, err := b.DescribeTable(ctx, "main", "mixed")
	if err != nil {
		t.Fatal(err)
	}
	q := TableQuery{}
	last, err := q.BrowsePage(ctx, b, "main", "mixed", cols, 2, 1, PageCursor{})
	if err != nil {
		t.Fatal(err)
	}
	first, err := q.BrowsePage(ctx, b, "main", "mixed", cols, 2, 0, q.Cursor(cols, last, true))
	if err != nil || len(first.Rows) != 2 || first.IsBinary(0, 1) || !first.IsBinary(1, 1) {
		t.Fatal("misaligned BLOB flag after reversing", first, err)
	}
}
