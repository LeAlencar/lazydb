package completion

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

type scopeCatalog struct {
	db.Backend
	driver          string
	described, keys []string
	cancel          context.CancelFunc
}

func (c *scopeCatalog) Driver() string      { return c.driver }
func (*scopeCatalog) DefaultSchema() string { return "main" }
func (c *scopeCatalog) DescribeTable(ctx context.Context, schema, table string) ([]db.ColumnInfo, error) {
	c.described = append(c.described, table)
	if c.cancel != nil {
		c.cancel()
		return nil, ctx.Err()
	}
	switch table {
	case "orders":
		return []db.ColumnInfo{{Name: "id"}, {Name: "total"}}, nil
	case "customers":
		return []db.ColumnInfo{{Name: "id"}, {Name: "name"}}, nil
	}
	return nil, fmt.Errorf("unexpected lookup %s.%s", schema, table)
}
func (c *scopeCatalog) ListForeignKeys(ctx context.Context, schema, table string) ([]db.ForeignKey, error) {
	c.keys = append(c.keys, table)
	if table == "orders" {
		return []db.ForeignKey{{Schema: "main", Table: "customers", Columns: []string{"customer_id"}, References: []string{"id"}}}, nil
	}
	return nil, nil
}

var scopeTables = []db.TableInfo{{Schema: "main", Name: "orders"}, {Schema: "main", Name: "customers"}}

func scopeSQL(got Matches) []string {
	sql := make([]string, len(got.Items))
	for i, item := range got.Items {
		sql[i] = item.SQL
	}
	return sql
}

func TestScopeDialectInsertion(t *testing.T) {
	for _, tc := range []struct{ driver, label, income string }{
		{"postgres", `"名""前"`, `"income"`},
		{"cockroachdb", `"名""前"`, `"income"`},
		{"sqlite", `"名""前"`, `"Income"`},
		{"duckdb", `"名""前"`, `"Income"`},
		{"oracle", `"名""前"`, `"INCOME"`},
		{"sqlserver", "[名]]前]", "[Income]"},
		{"mysql", "`名``前`", "`Income`"},
		{"mariadb", "`名``前`", "`Income`"},
		{"clickhouse", "`名\\`前`", "`Income`"},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			b := &scopeCatalog{driver: tc.driver}
			head := "-- 東京\nWITH 取引 AS (SELECT o.id AS " + tc.label + ", SUM(o.total) AS Income FROM orders o) SELECT 明."
			tail := " FROM 取引 明"
			got, sql := at(t, b, scopeTables, head+"|"+tail)
			if sql != head+tc.label+tail || !slices.Equal(scopeSQL(got), []string{tc.label, tc.income}) || got.Partial {
				t.Fatalf("%s: %+v", sql, got)
			}
			got, sql = at(t, b, scopeTables, head+strings.Replace(tc.label, "前", "|前", 1)+tail)
			if sql != head+tc.label+tail || !slices.Equal(scopeSQL(got), []string{tc.label}) || len(b.described)+len(b.keys) != 0 {
				t.Fatalf("%s: %+v, catalog calls %v %v", sql, got, b.described, b.keys)
			}
		})
	}
}

func TestScopeResolution(t *testing.T) {
	for _, tc := range []struct {
		draft           string
		want, described []string
	}{
		{"WITH|", []string{"WITH"}, nil},
		{`WITH recent(order_id, "値") AS (SELECT o.id AS hidden, o.total FROM orders o) SELECT r.| FROM recent r`, []string{`"order_id"`, `"値"`}, nil},
		{`WITH t("foo.bar", n) AS (VALUES ('a',1)) SELECT t.| FROM t`, []string{`"foo.bar"`, `"n"`}, nil},
		{`SELECT x.| FROM (SELECT id FROM orders) x(renamed)`, []string{`"renamed"`}, nil},
		{`WITH a AS (SELECT o.id, o.total amount FROM orders o), b AS (SELECT * FROM a) SELECT x.| FROM b x`, []string{`"id"`, `"amount"`}, nil},
		{`WITH a AS (SELECT 1 AS n), b AS (SELECT a.| FROM a), c AS (SELECT 2 AS n) SELECT * FROM orders a`, []string{`"n"`}, nil},
		{`WITH a AS (SELECT 1 AS n) SELECT (WITH a AS (SELECT 2 AS v) SELECT a.| FROM a) FROM a`, []string{`"v"`}, nil},
		{`WITH orders AS (SELECT 1 AS n) SELECT x.| FROM orders x`, []string{`"n"`}, nil},
		{`WITH orders AS (SELECT 1 AS n) SELECT x.| FROM main.orders x`, []string{`"id"`, `"total"`}, []string{"orders"}},
		{`SELECT x.| FROM (SELECT o.id, coalesce(o.total,0) AS paid, COUNT(*) num, o.total*2 FROM orders o) AS x`, []string{`"id"`, `"paid"`, `"num"`}, nil},
		{`SELECT x.| FROM (SELECT c.* FROM orders o JOIN customers c ON TRUE) x`, []string{`"id"`, `"name"`}, []string{"customers"}},
		{`SELECT x.|, (SELECT x.total FROM orders x) FROM customers x`, []string{`"id"`, `"name"`}, []string{"customers"}},
		{`SELECT * FROM orders x WHERE EXISTS (SELECT coalesce(x.|,0) FROM customers x)`, []string{`"id"`, `"name"`}, []string{"customers"}},
		{`SELECT COALESCE((SELECT (SELECT x.| FROM orders o) FROM customers x),0) FROM orders x`, []string{`"id"`, `"name"`}, []string{"customers"}},
		{`SELECT (SELECT o.| FROM customers c) FROM orders o`, []string{`"id"`, `"total"`}, []string{"orders"}},
		{`SELECT * FROM customers c WHERE EXISTS (SELECT 1 FROM orders o WHERE o.id=c.|`, []string{`"id"`, `"name"`}, []string{"customers"}},
		{`WITH a AS (SELECT o.| FROM orders o`, []string{`"id"`, `"total"`}, []string{"orders"}},
		{`SELECT * FROM (SELECT o.| FROM orders o`, []string{`"id"`, `"total"`}, []string{"orders"}},
		{`SELECT x.| FROM customers x /* FROM orders x ; ) */ WHERE x.name=$s$; FROM orders x$s$; SELECT 1 FROM orders x`, []string{`"id"`, `"name"`}, []string{"customers"}},
		{"SELECT 1 FROM orders x; SELECT x.| FROM customers x -- ; FROM orders x\n", []string{`"id"`, `"name"`}, []string{"customers"}},
		{`SELECT "X".| FROM orders x JOIN customers "X" ON TRUE`, []string{`"id"`, `"name"`}, []string{"customers"}},
		{`SELECT c."na| FROM customers c`, []string{`"name"`}, []string{"customers"}},
		{`WITH a AS (SELECT 1 AS n), b AS (SELECT * FROM |), c AS (SELECT 2) SELECT * FROM c`, []string{`"a"`, `"main"."orders"`, `"main"."customers"`}, nil},
		{`WITH orders AS (SELECT 1 AS n) SELECT * FROM or|`, []string{`"orders"`, `"main"."orders"`}, nil},
		{`WITH orders AS (SELECT 1 AS n) SELECT * FROM main.or|`, []string{`"orders"`}, nil},
		{`SELECT o.total AS net, o.id AS num FROM orders o ORDER BY n|`, []string{`"net"`, `"num"`}, []string{"orders"}},
		{`SELECT o.total AS net FROM orders o WHERE ne|`, nil, []string{"orders"}},
		{`SELECT * FROM orders o JOIN customers c ON o.id = x.| JOIN orders x ON TRUE`, nil, nil},
		{`SELECT * FROM orders o WHERE EXISTS (SELECT i| FROM customers c)`, []string{`c."id"`, `o."id"`, "IS NULL"}, []string{"customers", "orders"}},
	} {
		t.Run(tc.draft, func(t *testing.T) {
			b := &scopeCatalog{driver: "postgres"}
			got, _ := at(t, b, scopeTables, tc.draft)
			if !slices.Equal(scopeSQL(got), tc.want) || !slices.Equal(b.described, tc.described) || got.Partial {
				t.Fatalf("got %+v, described %v, want %v, described %v", got, b.described, tc.want, tc.described)
			}
		})
	}
}

func TestScopeOpaqueDialectText(t *testing.T) {
	for _, tc := range []struct{ driver, draft string }{
		{"mysql", "SELECT 1 # ) ; FROM orders x WHERE x.|\n"},
		{"mariadb", `SELECT 'it\'s ; FROM orders x WHERE x.|'`},
		{"postgres", `SELECT E'it\'s ; FROM orders x WHERE x.|'`},
		{"oracle", `SELECT q'[it's ; FROM orders x WHERE x.|]' FROM dual`},
	} {
		b := &scopeCatalog{driver: tc.driver}
		got, _ := at(t, b, scopeTables, tc.draft)
		if len(got.Items) != 0 || len(b.described) != 0 {
			t.Errorf("%s: %+v, calls %v", tc.driver, got, b.described)
		}
	}
}

func TestScopeOmitAmbiguousAndUnsupported(t *testing.T) {
	for _, draft := range []string{
		`WITH RECURSIVE a(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM a) SELECT a.| FROM a`,
		`WITH a AS (SELECT 1 AS n), a AS (SELECT 2 AS v) SELECT a.| FROM a`,
		`WITH a(a,) AS (SELECT 1) SELECT a.| FROM a`,
		`WITH a(n,n) AS (SELECT 1, 2) SELECT a.| FROM a`,
		`WITH a AS (SELECT b.| FROM b), b AS (SELECT 1 AS v) SELECT * FROM b`,
		`WITH a AS (SELECT x.| FROM orders o) SELECT * FROM customers x`,
		`SELECT * FROM orders o JOIN (SELECT o.| FROM customers c) x ON TRUE`,
		`SELECT * FROM orders o JOIN LATERAL (SELECT o.| FROM customers c) x ON TRUE`,
		`SELECT x.| FROM (SELECT x.id AS other FROM orders x) y`,
		`SELECT x.| FROM orders x JOIN customers x ON TRUE`,
		`SELECT x.| FROM (SELECT 1 AS id, 2 AS id) x`,
		`SELECT x.| FROM (SELECT id FROM orders o JOIN customers c ON TRUE) x`,
		`SELECT x.| FROM (SELECT 1 + 2, COUNT(*), NULL, 'abc', 42) x`,
		`SELECT x.| FROM (SELECT * FROM orders o JOIN customers c ON TRUE) x`,
		`SELECT x.| FROM (SELECT 1 AS n UNION SELECT 2 AS v) x`,
		`SELECT * FROM orders x WHERE EXISTS (SELECT x.| FROM missing x)`,
		`SELECT * FROM orders x WHERE EXISTS (SELECT x.| FROM orders() x)`,
		`SELECT x.| FROM orders "X"`,
		`SELECT x.| FROM orders x)`,
		`SELECT x.| FROM (SELECT * FROM orders x`,
		`SELECT /* x.| FROM orders x */ 1`,
		`SELECT 1; SELECT 'x.| FROM orders x'`,
		"SELECT " + strings.Repeat("(", 100) + "SELECT x.| FROM orders x",
	} {
		b := &scopeCatalog{driver: "postgres"}
		got, _ := at(t, b, scopeTables, draft)
		if len(got.Items) != 0 || len(b.described)+len(b.keys) != 0 {
			t.Errorf("%q: %+v, calls %v %v", draft, got, b.described, b.keys)
		}
	}
}

func TestScopeDemoInsertion(t *testing.T) {
	b, err := db.Open(t.Context(), db.DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	const demo = `WITH recent (buyer, amount) AS (
  SELECT customer_id, total FROM orders
)
SELECT sale.am|
FROM (SELECT buyer, amount AS amount_paid FROM recent) sale
WHERE EXISTS (
  SELECT 1 FROM customers c WHERE c.customer_id = sale.buyer
)`
	got, sql := at(t, b, scopeTables, demo)
	if sql != strings.Replace(demo, "am|", `"amount_paid"`, 1) || got.Partial {
		t.Fatalf("%s: %+v", sql, got)
	}
	if _, err := b.ReadQuery(t.Context(), sql, 1); err != nil {
		t.Fatal(err)
	}
}

func TestScopeJoinAndLimits(t *testing.T) {
	b := &scopeCatalog{driver: "postgres"}
	got, sql := at(t, b, scopeTables, `SELECT * FROM customers outer_c WHERE EXISTS (SELECT 1 FROM orders o JOIN cu|)`)
	if sql != `SELECT * FROM customers outer_c WHERE EXISTS (SELECT 1 FROM orders o JOIN "main"."customers" ON o."customer_id" = "customers"."id")` || !slices.Equal(b.keys, []string{"orders"}) || len(b.described) != 0 {
		t.Fatalf("%s: %+v %v %v", sql, got, b.keys, b.described)
	}
	b.keys = nil
	got, _ = at(t, b, scopeTables, `WITH a AS (SELECT * FROM orders) SELECT * FROM a JOIN cu|`)
	if !slices.Equal(scopeSQL(got), []string{`"main"."customers"`}) || len(b.keys)+len(b.described) != 0 {
		t.Fatalf("virtual table inferred a foreign key: %+v %v %v", got, b.keys, b.described)
	}
	var refs, labels []string
	for i := range maxItems + 1 {
		refs = append(refs, fmt.Sprintf("orders o%d", i))
		labels = append(labels, fmt.Sprintf("1 AS value%d", i))
	}
	got, _ = at(t, b, scopeTables, "SELECT | FROM "+strings.Join(refs, ", "))
	if !got.Partial || len(b.described) != 8 {
		t.Fatalf("%d calls, partial %v", len(b.described), got.Partial)
	}
	got, _ = at(t, b, scopeTables, "SELECT d.| FROM (SELECT "+strings.Join(labels, ", ")+") d")
	if !got.Partial || len(got.Items) != maxItems {
		t.Fatalf("%d items, partial %v", len(got.Items), got.Partial)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b.cancel, b.described = cancel, nil
	got = Suggest(ctx, b, scopeTables, "SELECT  FROM orders o JOIN customers c ON TRUE", 7)
	if len(b.described) != 1 || !got.Partial {
		t.Fatalf("cancelled request: %+v, calls %v", got, b.described)
	}
}
