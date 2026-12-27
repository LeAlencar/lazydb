package catalog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/db"
)

func TestSchemaComparison(t *testing.T) {
	from := Schema{Driver: "mysql", Schema: "alpha", items: map[Item]Properties{}, missing: map[section]bool{}}
	to := Schema{Driver: "postgres", Schema: "beta", items: map[Item]Properties{}, missing: map[section]bool{}}
	key := Item{"a.b", "foreign_key", "c"}
	from.items[key] = Properties{"target_schema": "alpha", "target_table": "p"}
	to.items[key] = Properties{"target_schema": "beta", "target_table": "p"}
	from.items[Item{"a", "foreign_key", "b.c"}] = Properties{"target_schema": "alpha"}
	from.items[Item{"a", "index", "x"}] = Properties{"unique": true}
	to.unavailable("", "index", "unavailable", "permission denied")
	d, err := CompareSchemas(t.Context(), from, to)
	if err != nil || !d.DifferentDialects || !d.Partial || len(d.Changes) != 1 || d.Changes[0].Object != "a" || d.Changes[0].Kind != "foreign_key" {
		t.Fatal(err, d)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = CompareSchemas(ctx, from, to); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// Create only disposable fixtures via a separate setup connection. The
// catalog reader uses a new read-only connection just like the CLI does.
func TestSchemaDriverIntegration(t *testing.T) {
	for _, env := range []string{"LAZYDB_TEST_DSN", "LAZYDB_TEST_MYSQL_DSN", "LAZYDB_TEST_MARIADB_DSN", "LAZYDB_TEST_SQLSERVER_DSN", "LAZYDB_TEST_ORACLE_DSN"} {
		t.Run(env, func(t *testing.T) {
			dsn := os.Getenv(env)
			if dsn == "" {
				t.Skip("set " + env + " to an isolated database")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			setup, err := db.Open(ctx, dsn, false)
			if err != nil {
				t.Fatal("cannot open fixture database")
			}
			defer setup.Close()
			base := fmt.Sprintf("sd%d", time.Now().UnixNano())
			fold := func(s string) string {
				if setup.Driver() == "oracle" {
					return strings.ToUpper(s)
				}
				return s
			}
			parent, child, view := fold(base+"p"), fold(base+"c"), fold(base+"v")
			create := func(kind, name, sql string) func() {
				t.Helper()
				if _, err := setup.ExecuteQuery(ctx, "CREATE "+kind+" "+name+" "+sql); err != nil {
					t.Fatal(err)
				}
				return func() {
					cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
					defer stop()
					drop := "DROP " + kind + " " + name
					if kind == "TABLE" && setup.Driver() == "oracle" {
						drop += " PURGE"
					}
					if _, err := setup.ExecuteQuery(cleanup, drop); err != nil {
						t.Error(err)
					}
				}
			}
			defer create("TABLE", parent, "(z INT NOT NULL, a INT NOT NULL, PRIMARY KEY(z,a))")()
			defer create("TABLE", child, "(x INT, y INT DEFAULT 10, qty INT, CONSTRAINT "+base+"u UNIQUE(y,x), CONSTRAINT "+base+"k CHECK (qty>0), CONSTRAINT "+base+"f FOREIGN KEY(y,x) REFERENCES "+parent+"(z,a))")()
			// The isolated Oracle account need not have CREATE VIEW.
			if setup.Driver() != "oracle" {
				defer create("VIEW", view, "AS SELECT y FROM "+child)()
			}
			if _, err := setup.ExecuteQuery(ctx, "CREATE INDEX "+base+"i ON "+child+"(x,y)"); err != nil {
				t.Fatal(err)
			}
			b, err := db.Open(ctx, dsn, true)
			if err != nil {
				t.Fatal("cannot open reader")
			}
			defer b.Close()
			s, err := ReadSchema(ctx, b, "fixture")
			if err != nil {
				t.Fatal(err)
			}
			for _, issue := range s.Issues {
				if issue.Status != "visibility" && (issue.Object == "" || strings.HasPrefix(issue.Object, fold(base))) {
					t.Error("unexpected incomplete metadata", issue)
				}
			}
			find := func(object, kind, name string) Properties {
				t.Helper()
				for k, p := range s.items {
					if k.Object == object && k.Kind == kind && (name == "" || k.Name == fold(name)) {
						return p
					}
				}
				t.Fatalf("missing %s %s %s", object, kind, name)
				return nil
			}
			if setup.Driver() != "oracle" && find(view, "object", "")["type"] != "view" {
				t.Error("missing view")
			}
			if find(child, "column", "y")["default"] == nil || find(child, "column", "x")["nullable"] != true {
				t.Error("incomplete object or column metadata")
			}
			find(child, "check", base+"k")
			for _, test := range []struct{ object, kind, name, field, first, second string }{
				{parent, "primary_key", "", "columns", "z", "a"},
				{child, "unique", base + "u", "columns", "y", "x"},
				{child, "foreign_key", base + "f", "columns", "y", "x"},
				{child, "foreign_key", base + "f", "target_columns", "z", "a"},
				{child, "index", base + "i", "columns", "x", "y"},
			} {
				got := find(test.object, test.kind, test.name)[test.field]
				if !reflect.DeepEqual(got, []any{fold(test.first), fold(test.second)}) {
					t.Errorf("%s %s out of order: %v", test.kind, test.field, got)
				}
			}
			other, err := db.Open(ctx, db.DemoDSN, true)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			sqlite, err := ReadSchema(ctx, other, "sample")
			if err != nil {
				t.Fatal(err)
			}
			d, err := CompareSchemas(ctx, s, sqlite)
			if err != nil || !d.DifferentDialects || !slices.ContainsFunc(d.Changes, func(c Change) bool { return c.Object == child && c.Kind == "check" && c.Change == "from_only" }) {
				t.Fatal("missing cross-dialect difference", err)
			}
		})
	}
}
