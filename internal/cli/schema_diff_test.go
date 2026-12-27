package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/config"
)

func schemaFile(t *testing.T, name, fixture string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name+".sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.ExecContext(t.Context(), fixture); err != nil {
		t.Fatal(err)
	}
	run(t, "", 0, "connections", "add", name, "--sqlite", path)
	return path
}

func TestSchemaDiffCLI(t *testing.T) {
	isolatedCLI(t)
	const setup = `
	CREATE TABLE Parent (a INT,b INT,PRIMARY KEY (b,a));
	CREATE TABLE "Child.log"(id INTEGER PRIMARY KEY, x TEXT, y INT DEFAULT 'not_for_output',
		CONSTRAINT "Valid""Qty" CHECK ((y>0) AND x <> 'CHECK())'),
		UNIQUE(y,x), FOREIGN KEY (x,y) REFERENCES Parent);
	CREATE INDEX by_x ON "Child.log"(lower(x) DESC) WHERE y IS NOT NULL;
	CREATE TABLE same (n TEXT);
	INSERT INTO same VALUES ('private_row');
	CREATE VIEW v AS SELECT x FROM "Child.log";`
	a := schemaFile(t, "old", setup+`CREATE TABLE "A" (b INT);`)
	replacement := strings.NewReplacer("b,a", "a,b", "not_for_output", "secret_value", "y INT", "y TEXT NOT NULL",
		"y>0", "y>=0", "UNIQUE(y,x)", "UNIQUE(x,y)", "lower(x)", "upper(x)", "private_row", "another_row",
		"CREATE VIEW v AS SELECT x FROM \"Child.log\"", "CREATE TABLE v (x TEXT)")
	b := schemaFile(t, "new", replacement.Replace(setup)+"CREATE TABLE \"a\" (\"col\x1b\" INT);")
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	old, newer := read(a), read(b)
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	configBefore := read(path)
	out, _ := run(t, "ignored stdin", 0, "diff", "--from", "old", "--to", "new")
	again, _ := run(t, "", 0, "--from=old", "diff", "--to=new", "--timeout=5s", "--json")
	var d catalog.SchemaDiff
	if err := json.Unmarshal([]byte(out), &d); err != nil || out != again || d.From.Objects != 5 || d.To.Objects != 5 || d.Partial || d.DifferentDialects {
		t.Fatalf("bad comparison %v %s", err, out)
	}
	for _, want := range []struct{ object, kind, change, field string }{
		{"A", "object", "from_only", ""}, {"a", "object", "to_only", ""}, {"v", "object", "changed", "type"},
		{"Child.log", "column", "changed", "default"}, {"Child.log", "column", "changed", "nullable"},
		{"Child.log", "index", "changed", "definition"}, {"Child.log", "foreign_key", "changed", "target_columns"},
		{"Parent", "primary_key", "changed", "columns"}, {"Child.log", "unique", "changed", "columns"},
		{"Child.log", "check", "changed", "expression"},
	} {
		if !slices.ContainsFunc(d.Changes, func(c catalog.Change) bool {
			return c.Object == want.object && c.Kind == want.kind && c.Change == want.change && (want.field == "" || slices.Contains(c.Fields, want.field))
		}) {
			t.Errorf("missing %+v in %s", want, out)
		}
	}
	human, _ := run(t, "", 0, "diff", "--from", "old", "--to", "new", "--format", "table")
	for _, want := range []string{`"Child.log"."Valid\"Qty"`, `["b","a"] → ["a","b"]`, "default changed", "from only", "to only", "visible differences"} {
		if !strings.Contains(human, want) {
			t.Errorf("missing %q in %s", want, human)
		}
	}
	for _, private := range []string{"not_for_output", "secret_value", "private_row", "another_row", "CREATE ", "same", "\x1b", a, b} {
		if strings.Contains(out+human, private) {
			t.Fatal("leaked private or unchanged content")
		}
	}
	if !bytes.Equal(read(a), old) || !bytes.Equal(read(b), newer) || !bytes.Equal(read(path), configBefore) {
		t.Fatal("modified input or profile settings")
	}
	help, _ := run(t, "", 0, "diff", "--help", "--json")
	if !strings.Contains(help, "diff --from NAME --to NAME") || !strings.Contains(help, `"read_only":true`) {
		t.Fatal("schema comparison missing in help")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stdout, stderr bytes.Buffer
	if Run(ctx, "test", []string{"diff", "--from", "old", "--to", "new"}, nil, &stdout, &stderr) != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "canceled") {
		t.Fatal("ignored cancellation")
	}
}

func TestSchemaDiffPartial(t *testing.T) {
	isolatedCLI(t)
	schemaFile(t, "broken", `
		CREATE VIEW v AS SELECT * FROM absent;
		CREATE TABLE t(id INTEGER, CONSTRAINT c CHECK(id>1), CONSTRAINT c CHECK(id<9));
		CREATE TABLE orphan(x REFERENCES absent);`)
	schemaFile(t, "ok", `CREATE VIEW v AS SELECT 1 AS value;
		CREATE TABLE t(id TEXT, CONSTRAINT c CHECK(id<7));`)
	out, _ := run(t, "", 0, "diff", "--from", "broken", "--to", "ok")
	var d catalog.SchemaDiff
	if err := json.Unmarshal([]byte(out), &d); err != nil || !d.Partial {
		t.Fatal(err, out)
	}
	for _, status := range []string{"unavailable", "unsupported", "partial"} {
		if !slices.ContainsFunc(d.From.Issues, func(i catalog.SchemaIssue) bool { return i.Status == status }) {
			t.Fatal(status, out)
		}
	}
	for _, c := range d.Changes {
		if c.Object == "v" && c.Kind == "column" || c.Kind == "check" || c.Kind == "foreign_key" {
			t.Fatal("claimed a change for unknown metadata", out)
		}
	}
	human, _ := run(t, "", 0, "diff", "--from", "broken", "--to", "ok", "--format", "table")
	if !strings.Contains(human, "Partial comparison") || !strings.Contains(human, `column "t"."id"`) {
		t.Fatal(human)
	}
}

func TestSchemaDiffUnbounded(t *testing.T) {
	isolatedCLI(t)
	var fixture strings.Builder
	fixture.WriteString("BEGIN;")
	for i := range defaultLimit + 1 {
		fmt.Fprintf(&fixture, "CREATE TABLE t%04d (x int);", i)
	}
	fixture.WriteString("COMMIT;")
	path := schemaFile(t, "one", fixture.String())
	t.Setenv("SECOND_DB", config.SQLiteDSN(path))
	run(t, "", 0, "connections", "add", "two", "--env", "SECOND_DB")
	out, _ := run(t, "", 0, "diff", "--from", "one", "--to", "two")
	var d catalog.SchemaDiff
	if err := json.Unmarshal([]byte(out), &d); err != nil || d.From.Objects != defaultLimit+1 || d.To.Objects != defaultLimit+1 || d.Partial || d.Changes == nil || len(d.Changes) != 0 {
		t.Fatal(err, out)
	}
}
