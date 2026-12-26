package completion

import (
	"context"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
)

func at(t *testing.T, b db.Backend, tables []db.TableInfo, marker string) (Matches, string) {
	t.Helper()
	before, after, ok := strings.Cut(marker, "|")
	if !ok {
		t.Fatal("missing test caret")
	}
	input := before + after
	got := Suggest(t.Context(), b, tables, input, utf8.RuneCountInString(before))
	if len(got.Items) == 0 {
		return got, input
	}
	r := []rune(input)
	return got, string(r[:got.Start]) + got.Items[0].SQL + string(r[got.End:])
}

func TestDemoCompletion(t *testing.T) {
	b, err := db.Open(t.Context(), db.DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	tables, err := b.ListTables(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ draft, want string }{
		{"SEL|", "SELECT"},
		{"SELECT * FROM or|", `SELECT * FROM "main"."orders"`},
		{"SELECT * FROM main.or|ders WHERE id = 1", `SELECT * FROM main."orders" WHERE id = 1`},
		{"SELECT o.cu| FROM orders AS o", `SELECT o."customer_id" FROM orders AS o`},
		{"SELECT 名.na| FROM customers 名", `SELECT 名."name" FROM customers 名`},
		{"SELECT o.to| FROM \"main\".\"orders\" o", `SELECT o."total" FROM "main"."orders" o`},
		{"SELECT * FROM orders o WHERE o.st|", `SELECT * FROM orders o WHERE o."status"`},
		{"SELECT * FROM orders o JOIN cu|", `SELECT * FROM orders o JOIN "main"."customers" ON o."customer_id" = "customers"."customer_id"`},
		{"SELECT * FROM customers c JOIN orders o ON |", `SELECT * FROM customers c JOIN orders o ON o."customer_id" = c."customer_id"`},
		{"SELECT * FROM orders; SELECT c.na| FROM customers c", `SELECT * FROM orders; SELECT c."name" FROM customers c`},
		{"SELECT 'not FROM orders o', c.na| FROM customers c", `SELECT 'not FROM orders o', c."name" FROM customers c`},
	} {
		t.Run(tc.draft, func(t *testing.T) {
			got, sql := at(t, b, tables, tc.draft)
			if sql != tc.want || got.Partial {
				t.Fatalf("%q\n%+v", sql, got)
			}
			if sql != "SELECT" && !strings.Contains(sql, ";") {
				if _, err := b.ReadQuery(t.Context(), sql, 10); err != nil {
					t.Fatalf("%s: %s", sql, err)
				}
			}
		})
	}
	for _, draft := range []string{"SELECT 'FROM |'", "SELECT $x$ FROM | $x$", "SELECT 1 -- FROM |", "SELECT /* nested /* comment */ FROM |", "SELECT 'it''s FROM |'", "SELECT x.| FROM orders o"} {
		got, _ := at(t, b, tables, draft)
		if len(got.Items) != 0 {
			t.Errorf("unsafe completion in %q: %+v", draft, got)
		}
	}
	got, _ := at(t, b, tables, "SELECT o| FROM orders o")
	if !slices.ContainsFunc(got.Items, func(x Item) bool { return x.SQL == "o." }) {
		t.Fatalf("missing alias: %+v", got)
	}
}

type catalog struct {
	db.Backend
	driver    string
	described []string
}

func (c *catalog) Driver() string      { return c.driver }
func (*catalog) DefaultSchema() string { return "main" }
func (c *catalog) DescribeTable(_ context.Context, schema, table string) ([]db.ColumnInfo, error) {
	c.described = append(c.described, table)
	return []db.ColumnInfo{{Name: "値"}, {Name: "invalid\ncolumn"}}, nil
}
func (*catalog) ListForeignKeys(_ context.Context, schema, table string) ([]db.ForeignKey, error) {
	return []db.ForeignKey{{Table: "parent", Schema: "main", Columns: []string{"x", "y"}, References: []string{"B", "A"}}}, nil
}

func TestCompositePredicatesAndDialects(t *testing.T) {
	tables := []db.TableInfo{{Schema: "main", Name: "child"}, {Schema: "main", Name: "parent"}}
	for _, driver := range []string{"sqlserver", "postgres", "oracle", "sqlite", "mysql", "mariadb"} {
		t.Run(driver, func(t *testing.T) {
			b := &catalog{driver: driver}
			q := func(s string) string { return db.QuoteIdentifier(driver, s) }
			got, sql := at(t, b, tables, "SELECT * FROM child k JOIN par|")
			want := "SELECT * FROM child k JOIN " + q("main") + "." + q("parent") + " ON k." + q("x") + " = " + q("parent") + "." + q("B") + " AND k." + q("y") + " = " + q("parent") + "." + q("A")
			if sql != want || len(b.described) != 0 {
				t.Fatalf("incorrect ordered pairs %q %+v", sql, got)
			}
			got, _ = at(t, b, tables, "SELECT k.| FROM child k JOIN parent p ON TRUE")
			if len(got.Items) != 1 || got.Items[0].SQL != q("値") || !slices.Equal(b.described, []string{"child"}) {
				t.Fatalf("qualified field lookup: %+v %+v", got, b.described)
			}
		})
	}
}

func TestLargeCatalogAndUnfinishedIdentifier(t *testing.T) {
	b := &catalog{driver: "sqlite"}
	tables := []db.TableInfo{{Schema: "main", Name: "orders"}}
	_, sql := at(t, b, tables, `SELECT * FROM "or| WHERE id=1`)
	if sql != `SELECT * FROM "main"."orders" WHERE id=1` {
		t.Fatal(sql)
	}
	for i := range maxItems {
		tables = append(tables, db.TableInfo{Schema: "main", Name: "table" + string(rune(0x4e00+i))})
	}
	got, _ := at(t, b, tables, "SELECT * FROM |")
	if !got.Partial || len(got.Items) != maxItems {
		t.Fatal("unbounded suggestions")
	}
	got, _ = at(t, b, tables, "SELECT * FROM table"+string(rune(0x4e00+maxItems-1))+"|")
	if got.Partial || len(got.Items) != 1 {
		t.Fatal("cutoff applied before prefix filtering")
	}
}
