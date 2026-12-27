package db

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
)

// checkParentPage passes the selected parent from each engine's composite
// foreign key fixture. Only the SQLite and Oracle fixtures insert a child.
func checkIncomingPage(t *testing.T, b Backend, outgoing ForeignKey, parent *QueryResult, values []string) {
	t.Helper()
	ctx := t.Context()
	keys, err := Incoming(ctx, b, outgoing.Schema, outgoing.Table)
	if err != nil || len(keys) != 1 {
		t.Fatalf("incoming keys: %+v %v", keys, err)
	}
	key := keys[0]
	if key.Name != outgoing.Name || key.Schema != outgoing.Schema || key.Table == "" || key.Table == outgoing.Table ||
		!slices.Equal(key.Columns, outgoing.References) || !slices.Equal(key.References, outgoing.Columns) {
		t.Fatalf("incorrect reverse of %+v: %+v", outgoing, key)
	}
	q, err := ChildQuery(key, parent, 0)
	if err != nil || len(q.Filters) != len(values) {
		t.Fatalf("child filters: %+v %v", q, err)
	}
	for i, f := range q.Filters {
		if f.Column != outgoing.Columns[i] || f.Null || f.Value != values[i] {
			t.Fatalf("incorrect child filter %d: %+v", i, f)
		}
	}
	cols, err := b.DescribeTable(ctx, key.Schema, key.Table)
	if err != nil {
		t.Fatal(err)
	}
	want := 0
	if b.Driver() == "sqlite" || b.Driver() == "oracle" {
		want = 1
	}
	page, err := q.Page(ctx, b, key.Schema, key.Table, cols, 2, 0)
	if err != nil || len(page.Rows) != want {
		t.Fatalf("child page: %+v %v", page, err)
	}
}

func TestIncomingDemo(t *testing.T) {
	ctx := t.Context()
	b, err := Open(ctx, DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	keys, err := Incoming(ctx, b, "main", "customers")
	if err != nil || len(keys) != 1 || keys[0].Table != "orders" {
		t.Fatalf("incoming keys: %+v %v", keys, err)
	}
	parent, err := b.ReadQuery(ctx, "SELECT * FROM customers WHERE customer_id = 2", 1)
	if err != nil {
		t.Fatal(err)
	}
	key := keys[0]
	q, err := ChildQuery(key, parent, 0)
	if err != nil {
		t.Fatal(err)
	}
	cols, err := b.DescribeTable(ctx, key.Schema, key.Table)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := q.Count(ctx, b, key.Schema, key.Table); err != nil || n != 2 {
		t.Fatalf("child count: %d %v", n, err)
	}
	for i, id := range []string{"102", "107"} {
		page, err := q.Page(ctx, b, key.Schema, key.Table, cols, 1, i)
		if err != nil || len(page.Rows) != 1 || page.Rows[0][0] != id {
			t.Fatalf("child page %d: %+v %v", i, page, err)
		}
	}
}

func TestIncomingSQLite(t *testing.T) {
	ctx := t.Context()
	b, err := Open(ctx, sqliteFixture(t), false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, stmt := range []string{
		`CREATE TABLE other ("First" INT, second INT, FOREIGN KEY ("First", second) REFERENCES "P""ARENT"(B,A))`,
		`CREATE TABLE people (id INTEGER PRIMARY KEY, manager INT REFERENCES people, mentor INT REFERENCES people(id))`,
		`ATTACH DATABASE ':memory:' AS extra`,
		`CREATE TABLE extra."p""arent" (id INTEGER PRIMARY KEY)`,
		`CREATE TABLE extra.child (pid INT REFERENCES "p""arent")`,
	} {
		if _, err := b.ExecuteQuery(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	// Both constraints have ID 0. One references an implicit PK in (b,a)
	// order, the other spells the parent identifiers in a different case.
	keys, err := Incoming(ctx, b, "main", `p"arent`)
	want := []ForeignKey{
		{Name: "fk_0", Columns: []string{"b", "a"}, Schema: "main", Table: "child", References: []string{"y", "x"}},
		{Name: "fk_0", Columns: []string{"b", "a"}, Schema: "main", Table: "other", References: []string{"First", "second"}},
	}
	if err != nil || !reflect.DeepEqual(keys, want) {
		t.Fatalf("incoming keys: %+v %v", keys, err)
	}
	keys, err = Incoming(ctx, b, "extra", `p"arent`)
	want = []ForeignKey{{Name: "fk_0", Columns: []string{"id"}, Schema: "extra", Table: "child", References: []string{"pid"}}}
	if err != nil || !reflect.DeepEqual(keys, want) {
		t.Fatalf("attached schema keys: %+v %v", keys, err)
	}
	keys, err = Incoming(ctx, b, "main", "people")
	outgoing, outErr := b.ListForeignKeys(ctx, "main", "people")
	if err != nil || outErr != nil || len(keys) != 2 || len(outgoing) != 2 {
		t.Fatalf("self references: %+v %v %v", keys, err, outErr)
	}
	for i, k := range outgoing {
		k.Columns, k.References = k.References, k.Columns
		if !reflect.DeepEqual(keys[i], k) {
			t.Fatalf("incoming %+v, want %+v", keys[i], k)
		}
	}
	if keys, err := Incoming(ctx, b, "main", "child"); err != nil || len(keys) != 0 {
		t.Fatalf("unexpected children: %+v %v", keys, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Incoming(canceled, b, "main", "people"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestChildQuery(t *testing.T) {
	ctx := t.Context()
	b, err := Open(ctx, DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	r, err := b.ReadQuery(ctx, `SELECT 'NULL' AS b, '' AS a
		UNION ALL SELECT 'O''Brien', '  text  '
		UNION ALL SELECT NULL, 'text'
		UNION ALL SELECT X'4142', 'text'`, 4)
	if err != nil {
		t.Fatal(err)
	}
	key := ForeignKey{Columns: []string{"a", "b"}, References: []string{"x", "y"}}
	for i, want := range [][]Filter{
		{{Column: "x", Value: ""}, {Column: "y", Value: "NULL"}},
		{{Column: "x", Value: "  text  "}, {Column: "y", Value: "O'Brien"}},
	} {
		q, err := ChildQuery(key, r, i)
		if err != nil || !reflect.DeepEqual(q.Filters, want) {
			t.Fatalf("row %d: %+v %v", i, q, err)
		}
	}
	for _, test := range []struct {
		name string
		key  ForeignKey
		row  *QueryResult
		pos  int
	}{
		{"no result", key, nil, 0},
		{"negative", key, r, -1},
		{"past end", key, r, 4},
		{"NULL", key, r, 2},
		{"binary", key, r, 3},
		{"missing", key, &QueryResult{Columns: []string{"a", "B"}, Rows: r.Rows}, 0},
		{"short row", key, &QueryResult{Columns: r.Columns, Rows: [][]string{{"x"}}}, 0},
		{"duplicate", key, &QueryResult{Columns: []string{"a", "b", "a"}, Rows: [][]string{{"x", "y", "z"}}}, 0},
		{"no key", ForeignKey{}, r, 0},
		{"unpaired", ForeignKey{Columns: key.Columns, References: []string{"x"}}, r, 0},
		{"unnamed", ForeignKey{Columns: key.Columns, References: []string{"x", ""}}, r, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			if q, err := ChildQuery(test.key, test.row, test.pos); err == nil || q.Active() {
				t.Fatalf("unexpected query %+v, error %v", q, err)
			}
		})
	}
}
