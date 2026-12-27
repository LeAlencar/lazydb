package db

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func testPager(t *testing.T, b Backend, key []byte, scope ...string) *QueryPager {
	t.Helper()
	p, err := NewQueryPager(b, key, scope...)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Each engine's existing three-row fixture has a composite primary key
// with a quoted identifier, including embedded delimiters on most engines.
func checkQueryPages(t *testing.T, b Backend, schema, table string, cols []ColumnInfo) {
	t.Helper()
	quote := func(name string) string { return QuoteIdentifier(b.Driver(), name) }
	first, second := quote(cols[0].Name), quote(cols[1].Name)
	stmt := "SELECT " + quote(cols[2].Name) + ", " + second + ", " + first +
		" FROM " + quote(schema) + "." + quote(table) + " ORDER BY " + first
	p := testPager(t, b, nil)
	if _, _, err := p.Read(t.Context(), stmt, 1, ""); !errors.Is(err, ErrPageOrder) {
		t.Fatalf("incomplete composite key: %v", err)
	}
	checkPagesMatch(t, p, stmt+" ASC, "+second+" DESC", 2, 3)
}

func checkPagesMatch(t *testing.T, p *QueryPager, stmt string, size, count int) {
	t.Helper()
	ctx := t.Context()
	whole, err := p.pool.ReadQuery(ctx, stmt, count+1)
	if err != nil || len(whole.Rows) != count {
		t.Fatalf("unpaged fixture: %v", err)
	}
	var token string
	for i := 0; i < count; i += size {
		page, next, err := p.Read(ctx, stmt, size, token)
		if err != nil {
			t.Fatalf("page at %d: %v", i, err)
		}
		end := min(count, i+size)
		if !slices.Equal(page.Columns, whole.Columns) || !reflect.DeepEqual(page.Rows, whole.Rows[i:end]) ||
			!reflect.DeepEqual(page.Nulls, whole.Nulls[i:end]) || page.Truncated != (end < count) || (next != "") != page.Truncated {
			t.Fatalf("page at %d disagrees with unpaged fixture", i)
		}
		token = next
	}
}

func TestQueryPageOrderAndEnd(t *testing.T) {
	ctx := t.Context()
	b, err := Open(ctx, sqliteFixture(t), false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := b.ExecuteQuery(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TABLE items (part INT NOT NULL, id TEXT NOT NULL, tag TEXT, note TEXT, PRIMARY KEY (id, part))")
	exec("INSERT INTO items VALUES (1,'a','same',NULL),(1,'b','same','NULL'),(2,'b','same',''),(2,'a',NULL,'雪')")
	p := testPager(t, b, nil)
	const stmt = "SELECT note, tag, note, id FROM main.items ORDER BY tag DESC, part, id DESC;"
	for _, size := range []int{1, 2, 3, MaxPageSize} {
		checkPagesMatch(t, p, stmt, size, 4)
	}
	checkPagesMatch(t, p, "SELECT * FROM items ORDER BY id, part", 2, 4)
	for _, order := range []string{"tag", "part", "tag, id", "part, tag, id", "part, id, tag", "part, id, id", "missing, part, id"} {
		if _, _, err := p.Read(ctx, "SELECT * FROM items ORDER BY "+order, 1, ""); !errors.Is(err, ErrPageOrder) {
			t.Errorf("accepted invalid order %q: %v", order, err)
		}
	}
	_, token, err := p.Read(ctx, stmt, 2, "")
	if err != nil || token == "" {
		t.Fatal("expected continuation")
	}
	exec("DELETE FROM items")
	for _, in := range []string{token, ""} {
		last, next, err := p.Read(ctx, stmt, 2, in)
		if err != nil || len(last.Rows) != 0 || last.Truncated || next != "" || !slices.Equal(last.Columns, []string{"note", "tag", "note", "id"}) {
			t.Fatalf("empty page: %v", err)
		}
	}
	exec("DROP TABLE items")
	exec("CREATE TABLE items (part INT, id TEXT, tag TEXT, note TEXT, PRIMARY KEY (id, part))")
	if _, _, err := p.Read(ctx, stmt, 2, token); !errors.Is(err, ErrPageOrder) {
		t.Fatal("accepted nullable primary key after a schema change")
	}
}

func TestQueryPageShape(t *testing.T) {
	p := testPager(t, streamDemo(t), nil)
	for _, sql := range []string{
		"SELECT id FROM orders", "SELECT * FROM orders ORDER BY 1", "SELECT * FROM orders ORDER BY id,",
		"SELECT id FROM orders ORDER BY status", "SELECT * FROM orders ORDER BY id DESC ASC",
		"SELECT * FROM orders ORDER BY id LIMIT 1", "SELECT * FROM orders ORDER BY id OFFSET 1",
		"SELECT * FROM orders ORDER BY id; DELETE FROM orders", "SELECT * FROM orders ORDER BY id -- x",
		"SELECT * FROM orders WHERE status='paid' ORDER BY id", "SELECT * FROM orders ORDER BY random(), id",
		"SELECT * FROM orders ORDER BY status COLLATE NOCASE, id", "SELECT * FROM orders ORDER BY id NULLS FIRST",
		"SELECT * FROM orders JOIN customers USING (customer_id) ORDER BY id",
		"SELECT * FROM (SELECT * FROM orders) ORDER BY id", "SELECT * FROM pending_orders ORDER BY id",
		"SELECT id AS status FROM orders ORDER BY status", "SELECT DISTINCT status FROM orders ORDER BY id",
		"SELECT * FROM orders ORDER BY id\x00", "SELECT * FROM orders ORDER BY id; ;",
		"SELECT missing FROM orders ORDER BY id", "WITH q AS (SELECT * FROM orders) SELECT * FROM q ORDER BY id",
	} {
		if _, _, err := p.Read(t.Context(), sql, 2, ""); err == nil {
			t.Errorf("accepted %q", sql)
		}
	}
	if _, err := parsePageSelect("postgres", "public", "SELECT * FROM orders ORDER BY id"); !errors.Is(err, ErrPageSchema) {
		t.Fatal("accepted ambiguous PostgreSQL search path")
	}
	checkPagesMatch(t, p, "select *\nfrom orders order by status, id desc ;", 3, 7)
}

func TestQueryPageContinuation(t *testing.T) {
	ctx := t.Context()
	b := streamDemo(t)
	key := make([]byte, 32)
	p := testPager(t, b, key, "private_value", "jump-host")
	const sql = "SELECT id FROM orders ORDER BY id"
	_, token, err := p.Read(ctx, sql, 1, "")
	if err != nil || token == "" {
		t.Fatal("missing first continuation")
	}
	for _, limit := range []int{0, -1, MaxPageSize + 1} {
		if _, _, err := p.Read(ctx, sql, limit, token); err == nil {
			t.Errorf("accepted size %d", limit)
		}
	}
	other := testPager(t, b, key, "private_value", "other-host")
	for _, tc := range []struct {
		p          *QueryPager
		sql, token string
	}{
		{p, sql + " ", token}, {other, sql, token}, {testPager(t, b, nil), sql, token},
		{p, sql, token[1:]}, {p, sql, "private_value"}, {p, sql, strings.Repeat("x", 4096)},
		{p, sql, string(token[0]^1) + token[1:]},
	} {
		if r, next, err := tc.p.Read(ctx, tc.sql, 1, tc.token); !errors.Is(err, ErrPageToken) || r != nil || next != "" {
			t.Error("accepted or echoed mismatched continuation")
		}
	}
	aad := append(p.target[:], sql...)
	offset, expiry, err := p.position(token, aad, time.Now())
	if err != nil || offset != 1 || time.Until(time.Unix(expiry, 0)) > PageLifetime {
		t.Fatal("invalid initial boundary")
	}
	if _, _, err := p.position(token, aad, time.Unix(expiry, 0)); !errors.Is(err, ErrPageToken) {
		t.Fatal("accepted expired continuation")
	}
	// A replay within the same traversal can choose a different size.
	for range 2 {
		page, next, err := p.Read(ctx, sql, 3, token)
		if err != nil || len(page.Rows) != 3 || page.Rows[0][0] != "102" {
			t.Fatal("unexpected continuation")
		}
		pos, end, err := p.position(next, aad, time.Now())
		if err != nil || pos != 4 || end != expiry {
			t.Fatal("continuation moved the deadline or wrong number of rows")
		}
	}
}

func TestQueryPageBindings(t *testing.T) {
	for _, tc := range []struct {
		driver, suffix string
		values         []any
	}{
		{"postgres", " LIMIT $1 OFFSET $2", []any{int64(4), int64(8)}},
		{"sqlite", " LIMIT ? OFFSET ?", []any{int64(4), int64(8)}},
		{"mysql", " LIMIT ? OFFSET ?", []any{int64(4), int64(8)}},
		{"mariadb", " LIMIT ? OFFSET ?", []any{int64(4), int64(8)}},
		{"sqlserver", " OFFSET @p1 ROWS FETCH NEXT @p2 ROWS ONLY", []any{int64(8), int64(4)}},
		{"oracle", " OFFSET :1 ROWS FETCH NEXT :2 ROWS ONLY", []any{int64(8), int64(4)}},
	} {
		d := browser{driver: tc.driver, quote: func(name string) string { return QuoteIdentifier(tc.driver, name) }}
		const name = "key\"`] with spaces"
		q, err := parsePageSelect(tc.driver, "", "SELECT * FROM s.t ORDER BY "+d.quote(name)+" DESC")
		if err != nil {
			t.Fatal(tc.driver, err)
		}
		stmt, args, err := q.statement(d, []editColumn{{name: name, primary: true}}, 8, 3)
		if err != nil || !strings.HasSuffix(stmt, tc.suffix) || !strings.Contains(stmt, d.quote(name)+" DESC") || !slices.Equal(args, tc.values) {
			t.Errorf("%s: SQL %q, arguments %v, error %v", tc.driver, stmt, args, err)
		}
	}
}
