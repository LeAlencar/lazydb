package db

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// No database handles are attached. A preview must only build SQL.
func TestTablePreviewDialects(t *testing.T) {
	for _, tc := range []struct {
		b                   Backend
		left, right, marker string
	}{
		{&postgresBackend{}, `"`, `"`, "$%d"},
		{&cockroachBackend{}, `"`, `"`, "$%d"},
		{&sqliteBackend{}, `"`, `"`, "?"},
		{&mysqlBackend{driver: "mysql"}, "`", "`", "?"},
		{&mysqlBackend{driver: "mariadb"}, "`", "`", "?"},
		{&sqlServer{}, "[", "]", "@p%d"},
		{&oracleBackend{}, `"`, `"`, ":%d"},
	} {
		t.Run(tc.b.Driver(), func(t *testing.T) {
			quote := func(x string) string { return tc.left + strings.ReplaceAll(x, tc.right, tc.right+tc.right) + tc.right }
			bind := func(n int) string {
				if tc.marker == "?" {
					return "?"
				}
				return fmt.Sprintf(tc.marker, n)
			}
			col := "odd" + tc.right + "name"
			columns := []ColumnInfo{{Name: "id", IsPrimary: true}, {Name: col}, {Name: "total"}}
			q := TableQuery{Sort: col, Desc: true, Filters: []Filter{
				{Column: col, Op: OpIn, Values: []string{"O'Brien", "雪"}},
				{Column: "total", Op: OpBetween, Values: []string{"10", "20"}},
				{Column: col, Op: OpContains, Value: "%_!["},
				{Column: "id", Null: true},
			}}
			sql, args, err := q.Preview(tc.b, "a schema", "tables", columns)
			if err != nil {
				t.Fatal(err)
			}
			want := "SELECT *\nFROM " + quote("a schema") + "." + quote("tables") +
				"\nWHERE " + quote(col) + " IN (" + bind(1) + ", " + bind(2) + ")" +
				"\n  AND " + quote("total") + " BETWEEN " + bind(3) + " AND " + bind(4) +
				"\n  AND " + quote(col) + " LIKE " + bind(5) + " ESCAPE '!'" +
				"\n  AND " + quote("id") + " IS NULL\nORDER BY " + quote(col) + " DESC, " + quote("id")
			pattern := "%!%!_!![%"
			if tc.b.Driver() == "sqlserver" {
				pattern = "%!%!_!!![%"
			}
			if sql != want || !reflect.DeepEqual(args, []any{"O'Brien", "雪", "10", "20", pattern}) {
				t.Fatalf("got %q %v, want %q", sql, args, want)
			}
			if _, _, err := q.Preview(tc.b, "a schema", "tables", columns[:1]); err == nil {
				t.Fatal("previewed stale columns")
			}
		})
	}
}
