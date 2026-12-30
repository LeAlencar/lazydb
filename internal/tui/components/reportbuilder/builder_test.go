package reportbuilder

import (
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

func TestBuilderQuotedNamesAndBindings(t *testing.T) {
	for _, tc := range []struct{ driver, name, quoted, table, bind string }{
		{"postgres", `x"{{fake:int}}`, `"x""{{fake:int}}"`, `"my.schema"."order"`, "$1"},
		{"sqlite", `x"; DELETE FROM t --`, `"x""; DELETE FROM t --"`, `"my.schema"."order"`, "?"},
		{"mysql", "c`ol", "`c``ol`", "`my.schema`.`order`", "?"},
		{"sqlserver", "c]ol", "[c]]ol]", "[my.schema].[order]", "@p1"},
		{"oracle", "東京", `"東京"`, `"my.schema"."order"`, ":1"},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			m, err := New(tc.driver, "my.schema", "order", []db.ColumnInfo{{Name: tc.name}, {Name: "ID", DataType: "integer"}, {Name: "id"}})
			if err != nil {
				t.Fatal(err)
			}
			for _, k := range []string{"right", "down", "down", "right", "tab", "up", "right", "right", "down", "right", "tab", "left", "tab"} {
				if m.Key(k, 60, 18) {
					t.Fatal("unexpected handoff")
				}
			}
			sql := m.Draft().SQL
			if !strings.HasPrefix(sql, "SELECT "+tc.quoted+",") || !strings.Contains(sql, "FROM "+tc.table+"\nWHERE ") ||
				!strings.Contains(sql, ">= {{p2:int}}") || !strings.Contains(sql, "= {{p3:text}}") || !strings.HasSuffix(sql, " DESC") || strings.Contains(sql, "GROUP BY") {
				t.Fatal(sql, m.problem)
			}
			tpl, err := reporttemplate.Parse("test", sql)
			if err != nil {
				t.Fatal(err)
			}
			args, err := tpl.Args([]string{"p3=O'Brien", "p2=42"})
			if err != nil || !slices.Equal(args, []any{int64(42), "O'Brien"}) || !strings.Contains(tpl.SQL(tc.driver), ">= "+tc.bind) || strings.Contains(tpl.SQL(tc.driver), "O'Brien") {
				t.Fatal("wrong bind order", err)
			}
		})
	}
}

func TestBuilderRejectsAmbiguousOrLossyNames(t *testing.T) {
	if _, err := New("sqlserver", "dbo", "t", []db.ColumnInfo{{Name: "x]{{p1:text}}"}}); err == nil {
		t.Fatal("an escaped name contributed a marker")
	}
	for _, name := range []string{"a", "x\x1b[31m", "x\t", ""} {
		if _, err := New("sqlite", "main", "t", []db.ColumnInfo{{Name: "a"}, {Name: name}}); err == nil {
			t.Fatal("accepted duplicate or uneditable catalog name")
		}
	}
}

func TestBuilderPreviewShortcutReturnsToOrigin(t *testing.T) {
	m, err := New("sqlite", "main", "t", []db.ColumnInfo{{Name: "id"}})
	if err != nil {
		t.Fatal(err)
	}
	m.Key("right", 32, 11)
	for step := projection; step <= ordering; step++ {
		m.Key("ctrl+p", 32, 11)
		if m.stage != preview || m.Back(reporttemplate.Draft{SQL: "manual edit"}) {
			t.Fatal("skipped preview or discarded manual SQL")
		}
		m.Key("shift+tab", 32, 11)
		if m.stage != step || m.fields[0].output != 1 {
			t.Fatal("lost the originating step or selection")
		}
		m.Key("tab", 32, 11)
	}
}

func TestBuilderTypesAndAggregateOnly(t *testing.T) {
	m, err := New("sqlite", "main", "t", []db.ColumnInfo{{Name: "n"}, {Name: "day", DataType: "DATE"}, {Name: "active", DataType: "boolean"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"right", "right", "tab", "right", "left", "down", "right", "t", "down", "right", "ctrl+p"} {
		m.Key(k, 32, 11)
	}
	if sql := m.Draft().SQL; sql != "SELECT COUNT(\"n\") AS \"n\"\nFROM \"main\".\"t\"\nWHERE \"day\" = {{p2:month}}\n  AND \"active\" = {{p3:bool}}" {
		t.Fatal(sql)
	}
}
