package reporttemplate

import (
	"reflect"
	"strings"
	"testing"
)

func TestWindowBounds(t *testing.T) {
	for _, tc := range []struct {
		kind, lower, upper, invalid string
		lo, hi                      any
	}{
		{"int", "09", "10", "9223372036854775808", int64(9), int64(10)},
		{"date", "2024-02-29", "2024-03-01", "2025-02-29", "2024-02-29", "2024-03-01"},
		{"month", "2025-12", "2026-01", "2025-13", "2025-12", "2026-01"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			sql := "SELECT {{filter:text}} FROM items i WHERE i.changed >= {{lower:TYPE}}\nAND i.changed < {{upper:TYPE}} AND n = {{n:int}} AND label = {{filter:text}} ORDER BY i.changed, id"
			tmpl, err := Parse("items", strings.ReplaceAll(sql, "TYPE", tc.kind))
			if err != nil {
				t.Fatal(err)
			}
			params := []string{"filter=private", "n=12"}
			w, err := tmpl.Window(params, tc.upper)
			if err != nil {
				t.Fatal(err)
			}
			args, err := w.Args(tc.lower)
			if err != nil || !reflect.DeepEqual(args, []any{"private", tc.lo, tc.hi, int64(12), "private"}) {
				t.Fatal(args, err)
			}
			other, err := tmpl.Window([]string{"n=012", "filter=private"}, tc.lower)
			if err != nil || other.ParameterDigest != w.ParameterDigest {
				t.Fatal("scope depended on bounds or spelling", err)
			}
			for _, input := range []string{tc.upper, tc.invalid, ""} {
				if _, err := w.Args(input); err == nil {
					t.Fatal("accepted invalid lower")
				}
			}
			if _, err := tmpl.Window(params, tc.invalid); err == nil {
				t.Fatal("accepted invalid upper")
			}
			if _, err := other.Args(tc.upper); err == nil {
				t.Fatal("accepted reversed bounds")
			}
		})
	}
}

func TestWindowRejectsAmbiguousMarkers(t *testing.T) {
	const sql = "SELECT id FROM items WHERE n >= {{lower:int}} AND n < {{upper:int}}"
	for _, s := range []string{
		"SELECT '{{lower:int}}' /* {{upper:int}} */",
		"SELECT {{lower:int}}, {{upper:int}}",
		strings.Replace(sql, ">=", ">", 1), strings.Replace(sql, "<", "<=", 1),
		strings.Replace(sql, "AND n", "AND m", 1),
		strings.Replace(sql, "upper:int", "upper:date", 1),
		strings.ReplaceAll(sql, "int", "text"), strings.ReplaceAll(sql, "int", "bool"),
		strings.Replace(sql, "SELECT id", "DELETE", 1),
		sql + " AND n >= {{lower:int}}", sql + " AND n < {{upper:int}}",
		sql + " OR true", sql + " ORDER BY id LIMIT 1", sql + " + 1",
	} {
		tmpl, err := Parse("items", s)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tmpl.Window(nil, "10"); err == nil {
			t.Fatal("accepted", s)
		}
	}
}
