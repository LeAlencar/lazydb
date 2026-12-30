package queryeditor

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
)

func statementAt(sql string, caret int, driver string) (string, error) {
	span, err := statementRangeAt(sql, caret, driver)
	return sql[span.lo:span.hi], err
}

func TestStatementAt(t *testing.T) {
	for _, tc := range []struct {
		driver, marked, want string
	}{
		{"sqlite", "SELECT 1;\nSELECT 2|;\nSELECT 3", "SELECT 2;"},
		{"sqlite", "SELECT 1;|\nSELECT 2", "SELECT 1;"},
		{"sqlite", "SELECT 1;|SELECT 2", "SELECT 2"},
		{"sqlite", "SELECT 1;  \n|", "SELECT 1;"},
		{"sqlite", "SELECT 1;\n  |SELECT 2; SELECT 'unfinished", "SELECT 2;"},
		{"sqlite", "SELECT 1; /* ; */ SELECT 'it''s;|OK' AS [a;b];SELECT 2", "/* ; */ SELECT 'it''s;OK' AS [a;b];"},
		{"sqlite", "SELECT 1; -- ;\nSELECT `a;``b`|;", "-- ;\nSELECT `a;``b`;"},
		{"sqlite", "SELECT '東京';\nSELECT 2 -- ;\n| + 3;", "SELECT 2 -- ;\n + 3;"},
		{"cockroachdb", "SELECT $$a;|b$$; SELECT 1", "SELECT $$a;b$$;"},
		{"postgres", "SELECT $q$qu'ote;| λ$q$, $$;$$; SELECT 1", "SELECT $q$qu'ote; λ$q$, $$;$$;"},
		{"postgres", `SELECT E'it\'s;|ok', "a"";b" FROM foo$tag$;`, `SELECT E'it\'s;ok', "a"";b" FROM foo$tag$;`},
		{"postgres", "SELECT 1; /* outer /* ; */ ; */ SELECT |2", "/* outer /* ; */ ; */ SELECT 2"},
		{"postgres", "DO $$ BEGIN PERFORM 1;| END; $$; SELECT 1", "DO $$ BEGIN PERFORM 1; END; $$;"},
		{"sqlserver", "SELECT [a]];b], /* nested /* ; */ ; */ N'λ;|';", "SELECT [a]];b], /* nested /* ; */ ; */ N'λ;';"},
		{"mysql", "SELECT 'it\\'s;|ok', `a;``b` # ;\n; SELECT 1", "SELECT 'it\\'s;ok', `a;``b` # ;\n;"},
		{"mysql", "SELECT 1--1; SELECT 2|;", "SELECT 2;"},
		{"mariadb", "SELECT 1; -- comment ;\nSELECT \"a;|b\";", "-- comment ;\nSELECT \"a;b\";"},
		{"oracle", "SELECT q'[don't;| break]', nq'π;π' FROM dual;", "SELECT q'[don't; break]', nq'π;π' FROM dual;"},
	} {
		before, after, marked := strings.Cut(tc.marked, "|")
		if !marked {
			t.Fatal("missing caret")
		}
		got, err := statementAt(before+after, len(before), tc.driver)
		if err != nil || got != tc.want {
			t.Errorf("%s %s: got %q, %v, want %q", tc.driver, tc.marked, got, err, tc.want)
		}
	}
}

func TestUnclearStatement(t *testing.T) {
	for _, tc := range []struct {
		driver, marked string
		want           error
	}{
		{"sqlite", "|", errNoStatement},
		{"sqlite", "SELECT 1;\n|\nSELECT 2;", errNoStatement},
		{"sqlite", "SELECT 1; -- |comment\nSELECT 2;", errNoStatement},
		{"sqlite", "/* only ; */|", errNoStatement},
		{"sqlite", "SELECT 1; ;|", errNoStatement},
		{"sqlite", "SELECT 'broken; SELECT 2|;", errOpenQuote},
		{"cockroachdb", "SELECT $$a;|b", errOpenQuote},
		{"postgres", "SELECT $q$; SELECT |2;", errOpenQuote},
		{"postgres", "CREATE FUNCTION f() RETURNS int LANGUAGE SQL BEGIN ATOMIC SELECT 1; SELECT |2; END;", errCompound},
		{"mysql", "SELECT 1; /* ; SELECT |2", errOpenQuote},
		{"mariadb", "DELIMITER //\nBEGIN SELECT 1; SELECT |2; END //", errCompound},
		{"sqlserver", "BEGIN TRY SELECT 1; SELECT |2; END TRY", errCompound},
		{"sqlserver", "ALTER PROC p AS SELECT 1; SELECT |2;", errCompound},
		{"oracle", "SELECT q'[unfinished;|'", errOpenQuote},
		{"oracle", "BEGIN a(); |b(); END;", errCompound},
		{"sqlite", "CREATE TRIGGER log AFTER INSERT ON x BEGIN SELECT 1; SELECT |2; END;", errCompound},
	} {
		before, after, _ := strings.Cut(tc.marked, "|")
		got, err := statementAt(before+after, len(before), tc.driver)
		if got != "" || !errors.Is(err, tc.want) {
			t.Errorf("%s %s: got %q, %v, want %v", tc.driver, tc.marked, got, err, tc.want)
		}
	}
}

func TestRunStatementPreservesDraftAndScope(t *testing.T) {
	m := setupModel()
	const draft = "SELECT '東京';\nSELECT 'João'; SELECT 3;"
	m.SetQuery(draft)
	col := utf8.RuneCountInString("SELECT 'João'; SELECT")
	m.setCursor(1, col)
	cmd := m.RunStatement("sqlite")
	if cmd == nil || cmd().(ExecuteQueryMsg).Query != "SELECT 3;" {
		t.Fatal("wrong statement after multibyte lines")
	}
	if !m.loading || m.RunStatement("sqlite") != nil || m.Run() != nil {
		t.Fatal("concurrent execution")
	}
	m.CancelRun()
	if m.SQL() != draft || m.textarea.Line() != 1 || m.textarea.Column() != col || m.loading {
		t.Fatal("cancel changed the draft or caret")
	}
	if len(m.history) != 1 || m.history[0] != "SELECT 3;" {
		t.Fatal(m.history)
	}
	if got := m.Run()().(ExecuteQueryMsg).Query; got != draft {
		t.Fatalf("whole-buffer execution sent %q", got)
	}
}

func TestRunKeyboardSelection(t *testing.T) {
	m := setupModel()
	const selected = "SELECT '東京'"
	const draft = "SELECT 1 UNION " + selected
	m.SetQuery(draft)
	for range utf8.RuneCountInString(selected) {
		m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	}
	if m.textarea.SelectedText() != selected || !strings.Contains(ansi.Strip(m.View()), "F6 selection") {
		t.Fatalf("selection %q was not visible", m.textarea.SelectedText())
	}
	cmd := m.RunStatement("postgres")
	if cmd == nil || cmd().(ExecuteQueryMsg).Query != selected {
		t.Fatal("selection did not override current statement")
	}
	m, _ = m.Update(QueryResultMsg{Result: sampleResult(), Query: selected})
	if m.SQL() != draft || m.textarea.SelectedText() != selected || m.Browsing() || !m.focused {
		t.Fatal("result changed the selection or focus")
	}
	if got := m.Run()().(ExecuteQueryMsg).Query; got != draft {
		t.Fatalf("F5 sent %q", got)
	}
}

func TestWhitespaceSelectionNeverFallsBackToDraft(t *testing.T) {
	m := setupModel()
	m.SetQuery("SELECT 1 ")
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	if m.RunStatement("sqlite") != nil || m.loading || m.notice == "" || len(m.history) != 0 {
		t.Fatal("an empty selection should leave the draft unexecuted")
	}
}

func TestStatementAgainstDemo(t *testing.T) {
	pool, err := db.Open(t.Context(), db.DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	m := setupModel()
	const draft = db.DemoQuery + "\nSELECT 'João; pedidos', COUNT(*) FROM orders WHERE customer_id = 2;\nSELECT unfinished"
	m.SetQuery(draft)
	m.setCursor(0, 3)
	if got := m.RunStatement(pool.Driver())().(ExecuteQueryMsg).Query; got != db.DemoQuery {
		t.Fatalf("unexpected demo SQL %q", got)
	}
	m.CancelRun()
	m.setCursor(strings.Count(db.DemoQuery, "\n")+1, 14)
	query := m.RunStatement(pool.Driver())().(ExecuteQueryMsg).Query
	result, err := pool.ExecuteQuery(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Rows) != 1 || result.Rows[0][0] != "João; pedidos" || result.Rows[0][1] != "2" || m.SQL() != draft {
		t.Fatalf("wrong query result %v or changed draft", result.Rows)
	}
}

func TestRunStatementDefersWithoutChangingResults(t *testing.T) {
	m := setupModel()
	data := sampleResult()
	m, _ = m.Update(QueryResultMsg{Result: data})
	m.SetQuery("SELECT 'open")
	ctx, _, _ := m.BeginCompletion(t.Context())
	if m.RunStatement("sqlite") != nil || m.Completing() || ctx.Err() == nil || m.notice != "" {
		t.Fatal("F6 should only dismiss completions")
	}
	if m.RunStatement("sqlite") != nil || m.notice == "" || !strings.Contains(ansi.Strip(m.View()), m.notice) {
		t.Fatal("missing feedback for incomplete statement")
	}
	m, _ = m.Update(keyPress('\''))
	if m.Results() != data || m.notice != "" || len(m.history) != 0 || m.loading {
		t.Fatal("incomplete statement replaced the previous result")
	}
	m, _ = m.Update(ctrlKeyPress("ctrl+o"))
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if got, row, col := m.SelectedCell(); got != data || row != 1 || col != 1 || m.RunStatement("sqlite") != nil {
		t.Fatal("unexpected selected result or ran SQL while browsing")
	}
	m, _ = m.Update(ctrlKeyPress("ctrl+o"))
	if m.RunStatement("sqlite") == nil {
		t.Fatal("completed statement did not run")
	}
	if got, _, _ := m.SelectedCell(); got != nil {
		t.Fatal("selected stale cell during execution")
	}
}
