package queryeditor

import (
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

var formatDrivers = []string{"postgres", "cockroachdb", "sqlite", "mysql", "mariadb", "sqlserver", "oracle", "clickhouse", "duckdb"}

func TestFormatGolden(t *testing.T) {
	for _, driver := range formatDrivers {
		t.Run(driver, func(t *testing.T) {
			data, err := os.ReadFile("testdata/format/" + driver + ".golden")
			if err != nil {
				t.Fatal(err)
			}
			src, want, ok := strings.Cut(strings.TrimSuffix(string(data), "\n"), "\n---\n")
			got, err := formatSQL(src, driver)
			if err != nil || !ok || got != want {
				t.Fatalf("format: %v\ngot:\n%s\nwant:\n%s", err, got, want)
			}
			checkFormat(t, driver, src, got)
		})
	}
}

func TestFormatCaretInFile(t *testing.T) {
	const prefix = "SELECT '東京;'; -- ;\n\n /* keep  , */  "
	const suffix = "  -- leave ;\n  SELECT 'still drafting"
	long := strings.Repeat("犬,  λ", 320)
	src := "select  '" + long + "',x from t where y=1;"
	want := "select '" + long + "', x\nfrom t\nwhere y=1;"
	for _, target := range []string{"犬", "x", "from", "y", ";"} {
		m := setupModel()
		m.SetSize(32, 12)
		draft := prefix + src + suffix
		m.SetQuery(draft)
		before := prefix + src[:strings.LastIndex(src, target)]
		m.setCursor(2, utf8.RuneCountInString(before[strings.LastIndexByte(before, '\n')+1:]))
		edit, err := m.PreviewFormat("sqlite")
		if err != nil {
			t.Fatal(err)
		}
		old, newText := edit.Review()
		if old != src || newText != want || m.SQL() != draft || m.caretByte(draft) != len(before) {
			t.Fatal("preview changed the draft, included unrelated SQL or lost the cursor")
		}
		if err := m.ApplyFormat(edit); err != nil || m.SQL() != prefix+want+suffix ||
			m.caretByte(m.SQL()) != len(prefix)+strings.LastIndex(want, target) {
			t.Fatalf("apply lost cursor at %s or changed surrounding text: %v", target, err)
		}
		m, _ = m.Update(ctrlKeyPress("ctrl+z"))
		if m.SQL() != draft || m.caretByte(draft) != len(before) || m.textarea.HasSelection() {
			t.Fatalf("undo lost cursor at %s", target)
		}
	}
}

func TestFormatTrailingCommentsAndBoundaries(t *testing.T) {
	for _, tc := range []struct{ driver, prefix, src, want, tail string }{
		{"sqlite", "select $p::name(a;b);\n", "select  2,3;", "select 2, 3;", "  -- keep ;\n"},
		{"postgres", "select $x$; DROP $x$;\n", "select  2,3;", "select 2, 3;", " /* ; */  "},
		{"mysql", "select `a;b`;\n", "select  2,3", "select 2, 3", " # ;\n"},
		{"oracle", "select q'[;]' from dual;", "select  2,3 from dual;", "select 2, 3\nfrom dual;", "\n"},
	} {
		m := setupModel()
		m.SetQuery(tc.prefix + tc.src + tc.tail)
		edit, err := m.PreviewFormat(tc.driver)
		if err != nil || m.ApplyFormat(edit) != nil || m.SQL() != tc.prefix+tc.want+tc.tail || m.caretByte(m.SQL()) != len(m.SQL()) {
			t.Errorf("%s: %q, %v", tc.driver, m.SQL(), err)
		}
	}
}

func TestFormatSelectionInFile(t *testing.T) {
	const prefix = "select  1;\n-- 記録\n  "
	const src = "select  '東京;',x\nfrom t where name=:where"
	const formatted = "select '東京;', x\nfrom t\nwhere name=:where"
	for _, backwards := range []bool{false, true} {
		for _, delim := range []string{"", ";"} {
			m := setupModel()
			m.SetSize(32, 12)
			draft := prefix + src + ";\nselect  1;"
			m.SetQuery(draft)
			direction := tea.KeyRight
			m.setCursor(2, 2)
			if backwards {
				direction = tea.KeyLeft
				m.setCursor(3, len("from t where name=:where"+delim))
			}
			for range src + delim {
				m, _ = m.Update(tea.KeyPressMsg{Code: direction, Mod: tea.ModShift})
			}
			cursor := m.caretByte(draft)
			edit, err := m.PreviewFormat("sqlite")
			if err != nil || m.textarea.SelectedText() != src+delim || m.caretByte(draft) != cursor {
				t.Fatalf("preview: %v, selection %q", err, m.textarea.SelectedText())
			}
			err = m.ApplyFormat(edit)
			if err != nil || m.SQL() != prefix+formatted+";\nselect  1;" || m.textarea.SelectedText() != formatted+delim ||
				(m.caretByte(m.SQL()) == len(prefix)) != backwards {
				t.Fatalf("apply: %v, selection %q", err, m.textarea.SelectedText())
			}
			m, _ = m.Update(ctrlKeyPress("ctrl+z"))
			if m.SQL() != draft || m.caretByte(draft) != cursor || m.textarea.SelectedText() != src+delim || m.CanUndoFormat() {
				t.Fatal("undo failed to restore selection, direction or draft")
			}
		}
	}
}

func TestFormatRefusesPartialSelection(t *testing.T) {
	for _, marked := range []string{
		"SELECT '|select  1,2|'", "SELECT 1; -- |select  1,2|", "/* |select  1,2| */ SELECT 3",
		"|select  1,2| from t", "|select  1,2; select 3|", "|select  1,2| union all select 3", "select 1;|   |",
	} {
		before, rest, _ := strings.Cut(marked, "|")
		selected, after, _ := strings.Cut(rest, "|")
		draft := before + selected + after
		m := setupModel()
		m.SetQuery(draft)
		m.setCursor(0, utf8.RuneCountInString(before))
		for range selected {
			m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
		}
		if _, err := m.PreviewFormat("sqlite"); err == nil || m.SQL() != draft || m.textarea.SelectedText() != selected || m.CanUndoFormat() {
			t.Fatalf("accepted or modified partial selection in %q", draft)
		}
	}
}

func TestFormatCaretBetweenStatements(t *testing.T) {
	m := setupModel()
	const sql = "select  1;\n\nselect  2;"
	m.SetQuery(sql)
	m.setCursor(1, 0)
	if _, err := m.PreviewFormat("sqlite"); err == nil || m.SQL() != sql {
		t.Fatal("formatted a different statement from a blank line")
	}
	m.setCursor(0, len("select  1;"))
	edit, err := m.PreviewFormat("sqlite")
	if err != nil || edit.SQL() != "select 1;\n\nselect  2;" {
		t.Fatalf("lost scope just after a semicolon: %v", err)
	}
}

func TestFormatRefusalLocation(t *testing.T) {
	for _, tc := range []struct{ driver, sql, location string }{
		{"sqlite", "SELECT 1;\n  SELECT  '東京', 'open", "Line 2, column 17."},
		{"sqlite", "select  1 from (select 2 from)", "Line 1, column 30."},
		{"postgres", "SELECT  '東京', 1)", "Line 1, column 16."},
		{"sqlite", "select  1 from (select 1", "Line 1, column 16."},
		{"mysql", "select  1\nwhere a in (select from t)", "Line 2, column 20."},
		{"oracle", "select  1\nfrom dual\nwhere", "Line 3, column 1."},
		{"sqlserver", "select  1\nGO\nselect  2", "Line 2, column 1."},
		{"sqlite", "select  row_number() over (order by )", "Line 1, column 37."},
	} {
		m := setupModel()
		m.SetQuery(tc.sql)
		if edit, err := m.PreviewFormat(tc.driver); err == nil || !strings.Contains(err.Error(), tc.location) || edit != nil || m.SQL() != tc.sql || m.CanUndoFormat() {
			t.Errorf("%q: got %v, wanted %s", tc.sql, err, tc.location)
		}
	}
}

func TestFormatDeclinesUnsafeStructures(t *testing.T) {
	for _, sql := range []string{
		"WITH a AS () SELECT  1 FROM a", "WITH x AS (SELECT id FROM t WHERE) SELECT  * FROM x",
		"SELECT  1 FROM t WHERE id =", "SELECT  a, FROM t", "SELECT  a FROM WHERE id = 3",
		"SELECT  x FROM t WHERE id IN (SELECT a; SELECT b)",
		"SELECT  count(*) OVER (PARTITION BY ORDER BY x) FROM t",
		"SELECT  " + strings.Repeat("(", 65) + "1" + strings.Repeat(")", 65),
		"CREATE TRIGGER a AFTER INSERT ON b BEGIN SELECT  1; SELECT  2;",
	} {
		m := setupModel()
		m.SetQuery(sql)
		if _, err := m.PreviewFormat("sqlite"); err == nil || m.SQL() != sql || m.CanUndoFormat() {
			t.Errorf("accepted or modified %q", sql)
		}
	}
}
