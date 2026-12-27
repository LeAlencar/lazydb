package reporttemplate

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestBoundArguments(t *testing.T) {
	const input = "SELECT {{note:text}}, {{n:int}}, {{ok:bool}}, {{note:text}}, {{when:date}}, {{month:month}}"
	report, err := parse("sales", input)
	if err != nil {
		t.Fatal(err)
	}
	const value = "O'Brien, = 東京; {{n:int}}\n"
	args, err := report.Args([]string{"month=2026-12", "n=-9", "when=2024-02-29", "note=" + value, "ok=false"})
	want := []any{value, int64(-9), false, value, "2024-02-29", "2026-12"}
	if err != nil || !reflect.DeepEqual(args, want) {
		t.Fatalf("args %v, err %v", args, err)
	}
	for driver, sql := range map[string]string{
		"postgres":  "SELECT $1, $2, $3, $4, $5, $6",
		"sqlite":    "SELECT ?, ?, ?, ?, ?, ?",
		"mysql":     "SELECT ?, ?, ?, ?, ?, ?",
		"mariadb":   "SELECT ?, ?, ?, ?, ?, ?",
		"oracle":    "SELECT :1, :2, :3, :4, :5, :6",
		"sqlserver": "SELECT @p1, @p2, @p3, @p4, @p5, @p6",
	} {
		if got := report.SQL(driver); got != sql {
			t.Errorf("%s statement %q", driver, got)
		}
	}
}

func TestMarkerScope(t *testing.T) {
	const sql = "-- {{ignored:bool}}\nSELECT 'it''s {{s:text}}', \"{{q:int}}\", [{{br:int}}], `{{bt:int}}`, /* {{bad}} */ {{n:int}}::int"
	report, err := parse("example", sql)
	if err != nil || !slices.Equal(report.Parameters, []Parameter{{Name: "n", Type: "int", Required: true}}) {
		t.Fatalf("metadata %v, err %v", report, err)
	}
	if got := report.SQL("postgres"); got != strings.Replace(sql, "{{n:int}}", "$1", 1) {
		t.Fatal(got)
	}

	for _, sql := range []string{
		"", " \n ", "\x00", "\xff", "SELECT '", "SELECT /*", "SELECT {{n:int}", "SELECT {{n}}",
		"SELECT {{.Func}}", "SELECT {{n:unknown}}", "SELECT {{bad name:int}}", "SELECT {{n:int}}, {{n:text}}",
		"SELECT /* outer /* inner */ */ 1",
		"SELECT ?", "SELECT $1", "SELECT :1", "SELECT @p1", "SELECT :n", "SELECT {{n:int}}, ?",
	} {
		if _, err := parse("example", sql); err == nil {
			t.Errorf("accepted %q", sql)
		}
	}
}

func TestParameterErrors(t *testing.T) {
	for kind, invalid := range map[string][]string{
		"month": {"2026-13", "26-01", "2026-1", "2026-01-01"},
		"date":  {"2023-02-29", "2026-12", "2024-02-01T00:00:00Z"},
		"int":   {"1.5", "0x10", "9223372036854775808", "", "1; SELECT 2"},
		"bool":  {"yes", "1", "", "TRUE"},
		"text":  {"\xff", "\x00"},
	} {
		report, err := parse("test", "SELECT {{p:"+kind+"}}")
		if err != nil {
			t.Fatal(err)
		}
		for _, value := range invalid {
			if _, err := report.Args([]string{"p=" + value}); err == nil {
				t.Errorf("accepted %q as %s", value, kind)
			}
		}
	}
}
