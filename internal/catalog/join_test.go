package catalog

import (
	"strings"
	"testing"
)

func TestJoinNameParser(t *testing.T) {
	for _, tc := range []struct {
		args     []string
		from, to Name
	}{
		{[]string{"Customers", "orders"}, Name{Schema: "main", Table: "Customers"}, Name{Schema: "main", Table: "orders"}},
		{[]string{"sales.Items", "public.v.whole"}, Name{Schema: "sales", Table: "Items"}, Name{Schema: "public", Table: "v.whole"}},
		{[]string{"Sales.Q", "O.Line", "p.ID"}, Name{Schema: "Sales.Q", Table: "O.Line"}, Name{Schema: "Sales.Q", Table: "p.ID"}},
	} {
		from, to, err := JoinNames("main", tc.args)
		if err != nil || from != tc.from || to != tc.to {
			t.Errorf("%v got %v → %v, %v", tc.args, from, to, err)
		}
	}
	for _, args := range [][]string{nil, {"t"}, {".t", "v"}, {"t", "schema."}, {"t", ""}, {"", "t", "v"}} {
		if _, _, err := JoinNames("main", args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestShortestJoinPaths(t *testing.T) {
	a, b, c, d := Name{"s", "a"}, Name{"s", "b"}, Name{"s", "c"}, Name{"s", "d"}
	g := joinGraph{}
	link := func(x, y Name) {
		g[x] = append(g[x], Step{From: x, To: y})
		g[y] = append(g[y], Step{From: y, To: x})
	}
	link(a, b)
	link(a, c)
	link(b, c)
	link(c, d)
	link(b, d)
	paths, truncated := g.shortest(t.Context(), a, d)
	if truncated || len(paths) != 2 || len(paths[0]) != 2 || len(paths[1]) != 2 || paths[0][0].To == paths[1][0].To {
		t.Fatal(paths)
	}
	if paths, _ := g.shortest(t.Context(), a, a); len(paths) != 0 {
		t.Fatal("cycle passed for self reference")
	}
	g[a] = append(g[a], Step{From: a, To: a})
	if paths, _ := g.shortest(t.Context(), a, a); len(paths) != 1 || len(paths[0]) != 1 {
		t.Fatal(paths)
	}
	for range 10 {
		link(a, d)
	}
	if paths, truncated := g.shortest(t.Context(), a, d); len(paths) != 8 || !truncated || len(paths[0]) != 1 {
		t.Fatal(paths, truncated)
	}
}

func TestJoinQuoting(t *testing.T) {
	s := Step{From: Name{"schema", `"A`}, To: Name{"other", "b"}, Columns: []string{"x]y"}, Targets: []string{"i`d"}}
	for driver, want := range map[string]string{
		"oracle": `"schema"."""A"`, "postgres": `"schema"."""A"`, "sqlite": `"schema"."""A"`,
		"mysql": "t1.`i``d`", "mariadb": "t1.`i``d`", "sqlserver": "t0.[x]]y]",
	} {
		if got := joinSQL(driver, []Step{s}); !strings.Contains(got, want) {
			t.Errorf("%s: %s", driver, got)
		}
	}
}
