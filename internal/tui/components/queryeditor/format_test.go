package queryeditor

import (
	"os"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/db"
)

func TestFormatSQL(t *testing.T) {
	for _, tc := range []struct {
		driver, sql, want string
	}{
		{"cockroachdb", "SELECT  $$x,  y$$,$1::STRING", "SELECT $$x,  y$$, $1::STRING"},
		{"postgres",
			`  SeLeCt  E'it\'s,  from',foo$tag$,$1::text,$tag$ ; ' where  x,y $tag$,"a"" b" from  t /* a /* b */ c */ where j->>'a' <> $$x,y$$;`,
			`SeLeCt E'it\'s,  from', foo$tag$, $1::text, $tag$ ; ' where  x,y $tag$, "a"" b"
from t /* a /* b */ c */
where j->>'a' <> $$x,y$$;`},
		{"postgres",
			"SELECT 'one'\n  'two',1.2e-3,a - -b,a || b, U&'d\\0061t' from t where x BETWEEN 1 AND 2",
			"SELECT 'one'\n  'two', 1.2e-3, a - -b, a || b, U&'d\\0061t'\nfrom t\nwhere x BETWEEN 1 AND 2"},
		{"sqlite",
			"select  [a,b],`c``d`,x'6162',?12,:from,@a,$p,$n::key(a,b) from café -- where ;  x\nwhere id=?;",
			"select [a,b], `c``d`, x'6162', ?12, :from, @a, $p, $n::key(a,b)\nfrom café -- where ;  x\nwhere id=?;"},
		{"mysql",
			"SELECT  `order  by`,_utf8mb4'João,  λ',1--1,? FROM  `a``b` # ; a,b\nWHERE c <=> ? limit 1",
			"SELECT `order  by`, _utf8mb4'João,  λ', 1--1, ?\nFROM `a``b` # ; a,b\nWHERE c <=> ?\nlimit 1"},
		{"mariadb",
			"insert  into `x`(a,b) values (?,?),(N'c,  d',\"x ; y\"); -- ;  end\r\n",
			"insert into `x`(a, b)\nvalues (?, ?), (N'c,  d', \"x ; y\"); -- ;  end\r\n"},
		{"sqlserver",
			"UPDATE  [table] SET [x]] y] = N'東京, ;',b=@where /* a /* b */ ; */ FROM #t WHERE id=@p1;",
			"UPDATE [table]\nSET [x]] y] = N'東京, ;', b=@where /* a /* b */ ; */\nFROM #t\nWHERE id=@p1;"},
		{"oracle",
			`SELECT /*+ INDEX(t,  i) */  q'[don't,  ; where]',nq'π a,b π',:1,:name from "T" t where a=:x order by a,b`,
			`SELECT /*+ INDEX(t,  i) */ q'[don't,  ; where]', nq'π a,b π', :1, :name
from "T" t
where a=:x
order by a, b`},
		{"oracle",
			"delete   from tab where id=:where",
			"delete from tab\nwhere id=:where"},
		{"sqlserver",
			"SELECT  @select,@@version FROM #order WHERE id=@from",
			"SELECT @select, @@version\nFROM #order\nWHERE id=@from"},
		{"mysql",
			"SELECT @select# where  a,b\nFROM t",
			"SELECT @select# where  a,b\nFROM t"},
		{"postgres",
			"INSERT INTO t(a,b) SELECT 1,2 UNION ALL SELECT 3,4 RETURNING a",
			"INSERT INTO t(a, b)\nSELECT 1, 2\nUNION ALL\nSELECT 3, 4\nRETURNING a"},
		{"sqlite",
			"with  x as (select a,b from t) select x.a,sum(x.b) from x left outer join y on x.a=y.a group by x.a having sum(x.b)>1 order by x.a",
			"with x as (\n  select a, b\n  from t\n)\nselect x.a, sum(x.b)\nfrom x\nleft outer join y on x.a=y.a\ngroup by x.a\nhaving sum(x.b)>1\norder by x.a"},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			got, err := formatSQL(tc.sql, tc.driver)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v\nwant %q", got, err, tc.want)
			}
			checkFormat(t, tc.driver, tc.sql, got)
		})
	}
}

func checkFormat(t *testing.T, driver, before, after string) {
	t.Helper()
	again, err := formatSQL(after, driver)
	if err != nil || again != after {
		t.Fatalf("second pass changed %q to %q, %v", after, again, err)
	}
	tokens := func(sql string) []string {
		var raw []string
		for sql != "" {
			sql = strings.TrimLeft(sql, " \t\r\n")
			if sql == "" {
				break
			}
			token, _, err := formatToken(sql, driver)
			if err != nil {
				t.Fatal(err)
			}
			raw = append(raw, token)
			sql = sql[len(token):]
		}
		return raw
	}
	if !slices.Equal(tokens(before), tokens(after)) {
		t.Fatalf("token or comment changed between %q and %q", before, after)
	}
}

func TestFormatRefusesAmbiguousSQL(t *testing.T) {
	for _, tc := range []struct{ driver, sql string }{
		{"", "select a,b from t"},
		{"other", "select a,b from t"},
		{"sqlite", " -- comment\n /* ; */ "},
		{"sqlite", "select"},
		{"sqlite", "select a,b from"},
		{"sqlite", "select 1; select 2"},
		{"sqlite", "select (a,b from t;"},
		{"sqlite", "select 1)"},
		{"sqlite", "select * from [broken"},
		{"sqlite", "select 'unclosed"},
		{"sqlite", "select 1 /* open"},
		{"sqlite", "select 1 */"},
		{"sqlite", "select 1 /* /* nested */ x */"},
		{"sqlite", "select 1\x00,2"},
		{"sqlite", "select 1,\xff"},
		{"sqlite", "select 1 -- x\rfrom t"},
		{"sqlite", "create trigger t after insert on a begin select 1; end"},
		{"postgres", "select $tag$; select 1"},
		{"postgres", "select 'a\\'b' from t"},
		{"postgres", "select 1 \\g"},
		{"postgres", "DO $$ BEGIN END $$"},
		{"postgres", "select * from `other`"},
		{"postgres", "select * from [other]"},
		{"postgres", "select a,b from {{table}}"},
		{"mysql", "SELECT 1 /*! UNION SELECT 2 */"},
		{"mysql", "select 'it\\'s  ok' from t"},
		{"mysql", "DELIMITER //"},
		{"mariadb", "SELECT /*M! SQL_NO_CACHE */ 1"},
		{"mariadb", "SELECT `oops"},
		{"sqlserver", "SELECT [x]] FROM y"},
		{"sqlserver", "SELECT 1\nGO\nSELECT 2"},
		{"sqlserver", "SELECT 1\nSELECT 2"},
		{"oracle", "begin select 1 into x from dual; end;"},
		{"oracle", "SELECT q'[unfinished' from dual"},
		{"oracle", "WITH FUNCTION f RETURN NUMBER IS BEGIN RETURN 1; END; SELECT f FROM dual"},
	} {
		if got, err := formatSQL(tc.sql, tc.driver); got != "" || err == nil {
			t.Errorf("%s %q: got %q, %v", tc.driver, tc.sql, got, err)
		}
	}
}

// Parse the replacement on each real engine as part of the opt-in matrix.
// Only these fixed test queries are submitted, never editor input.
func TestFormattedQueryOnEngine(t *testing.T) {
	const mysql = "SELECT  'a,  b; c' AS `from`,'c''d' AS x # ;\nWHERE 1=1"
	for _, tc := range []struct{ driver, env, sql string }{
		{"sqlite", "", "SELECT  'a,  b; c' AS [from],'c''d' AS x WHERE 1=1"},
		{"postgres", "LAZYDB_TEST_DSN", `SELECT  $$a,  b; c$$ AS "from",'c''d' AS x WHERE 1=1`},
		{"mysql", "LAZYDB_TEST_MYSQL_DSN", mysql},
		{"mariadb", "LAZYDB_TEST_MARIADB_DSN", mysql},
		{"sqlserver", "LAZYDB_TEST_SQLSERVER_DSN", "SELECT  N'a,  b; c' AS [from],'c''d' AS x WHERE 1=1"},
		{"oracle", "LAZYDB_TEST_ORACLE_DSN", `SELECT  q'[a,  b; c]' AS "from",'c''d' AS x FROM dual WHERE 1=1`},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			dsn := db.DemoDSN
			if tc.env != "" {
				dsn = os.Getenv(tc.env)
				if dsn == "" {
					t.Skipf("set %s to an isolated database", tc.env)
				}
			}
			pool, err := db.Open(t.Context(), dsn, true)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			got, err := formatSQL(tc.sql, pool.Driver())
			if err != nil || got == tc.sql || pool.Driver() != tc.driver {
				t.Fatalf("format for %s: %q, %v", pool.Driver(), got, err)
			}
			result, err := pool.ReadQuery(t.Context(), got, 1)
			if err != nil || len(result.Rows) != 1 || result.Columns[0] != "from" || !slices.Equal(result.Rows[0], []string{"a,  b; c", "c'd"}) {
				t.Fatalf("unexpected formatted result: %+v, %v", result, err)
			}
		})
	}
}

func FuzzFormatSQL(f *testing.F) {
	for _, sql := range []string{"SELECT 1,2 from t", "SELECT 1; --foo\r\n", "SELECT 'a ; b', $$x$$", "SELECT 1/*x*/", "WITH t AS (SELECT 1) SELECT * FROM t"} {
		f.Add(sql)
	}
	f.Fuzz(func(t *testing.T, sql string) {
		for _, driver := range formatDrivers {
			if got, err := formatSQL(sql, driver); err == nil {
				checkFormat(t, driver, sql, got)
			}
		}
	})
}

func TestFormatEditPreservesDraft(t *testing.T) {
	m := setupModel()
	const sql = "select  '東京',x from t"
	m.SetQuery(sql)
	m.setCursor(0, 10)
	owner, _, _ := m.BeginCompletion(t.Context())
	edit, err := m.PreviewFormat("sqlite")
	if err != nil || owner.Err() == nil || m.Completing() || !m.focused || m.SQL() != sql || m.textarea.Column() != 10 {
		t.Fatalf("preview lost focus, caret or draft: %v", err)
	}
	if err := m.ApplyFormat(edit); err != nil || !m.CanUndoFormat() || m.SQL() != "select '東京', x\nfrom t" {
		t.Fatalf("apply: %q, %v", m.SQL(), err)
	}
	if _, err := m.PreviewFormat("sqlite"); err == nil {
		t.Fatal("offered a no-op replacement")
	}
	m, cmd := m.Update(ctrlKeyPress("ctrl+z"))
	if cmd != nil || m.SQL() != sql || m.CanUndoFormat() || m.textarea.Column() != 10 || !m.focused || m.loading || len(m.history) != 0 {
		t.Fatal("undo failed to restore the original draft and caret")
	}
	m, _ = m.Update(keyPress('!'))
	if m.ApplyFormat(edit) == nil || !strings.Contains(m.SQL(), "!") {
		t.Fatal("overwrote a newer draft")
	}
	m.SetQuery(sql)
	m.textarea.CharLimit = 10
	if m.ApplyFormat(edit) == nil || m.SQL() != sql || m.CanUndoFormat() {
		t.Fatal("accepted a truncated edit")
	}
}

func TestFormatGuards(t *testing.T) {
	m := setupModel()
	m.SetQuery("SELECT 1,2 FROM t")
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	if _, err := m.PreviewFormat("sqlite"); err == nil || m.textarea.SelectedText() != "t" {
		t.Fatal("changed selection")
	}
	m.textarea.ClearSelection()
	m.Run()
	if _, err := m.PreviewFormat("sqlite"); err == nil || !m.loading {
		t.Fatal("interrupted execution")
	}
	m.CancelRun()
	edit, err := m.PreviewFormat("sqlite")
	if err != nil || m.ApplyFormat(edit) != nil {
		t.Fatal("expected an applicable edit")
	}
	// Clearing the selection left the caret immediately before t.
	m, _ = m.Update(tea.PasteMsg{Content: "!"})
	if m.SQL() != "SELECT 1, 2\nFROM !t" {
		t.Fatalf("format moved the insertion point: %q", m.SQL())
	}
	m, _ = m.Update(ctrlKeyPress("ctrl+z"))
	if m.CanUndoFormat() || m.SQL() != "SELECT 1, 2\nFROM !t" {
		t.Fatal("undo overwrote a later edit")
	}
}
