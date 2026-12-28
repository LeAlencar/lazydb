package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/audit"
	"github.com/lealencar/lazydb/internal/export"
)

// Each saved name points at a separate temporary SQLite file. The active
// profile and fallback URL must have no bearing on either read.
func TestQueryDiffProfiles(t *testing.T) {
	isolatedCLI(t)
	a := schemaFile(t, "stage", `CREATE TABLE items(tenant TEXT,id TEXT,v TEXT,token TEXT);
		INSERT INTO items VALUES ('a',NULL,NULL,'private-1'),('a','', 'same','private-2'),
			('a','4','gone','private-3'),('b','4','keep','private-4');`)
	b := schemaFile(t, "other", `CREATE TABLE items(token TEXT,v TEXT,id TEXT,tenant TEXT);
		INSERT INTO items VALUES ('private-4','keep','4','b'),('private-5','new','8','b'),
			('private-6','same','','a'),('private-1','',NULL,'a');`)
	run(t, "", 0, "connections", "add", "prod", "--sqlite", b, "--production")
	run(t, "", 0, "connections", "add", "unused", "--env", "UNUSED_FIXTURE")
	const query = "SELECT * FROM items ORDER BY tenant,id"
	args := []string{"diff", "query", "--from=stage", "--to=prod", "--key=tenant", "--key=id", "--mask", "ID", "--mask", " Token "}
	out, _ := run(t, query, 0, args...)
	var d queryDiffResult
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	if d.From != (queryDiffSide{"stage", false, "sqlite", 4}) || d.To != (queryDiffSide{"prod", true, "sqlite", 4}) ||
		d.Limit != defaultLimit || d.MaxBytes != export.DisplayMaxBytes || d.ReadTiming != queryDiffTiming ||
		!slices.Equal(d.MaskedColumns, []int{1, 3}) || !slices.Equal(d.Columns, []string{"tenant", "id", "v", "token"}) ||
		!slices.Equal(d.Key, []string{"tenant", "id"}) || d.Truncated || d.RowCount != 4 || d.UnchangedCount != 1 ||
		len(d.Changed) != 2 || len(d.Removed) != 1 || len(d.Inserted) != 1 {
		t.Fatal(out)
	}
	if !slices.Equal(d.Changed[0].Columns, []int{2}) || d.Changed[0].Before[1] != nil || d.Changed[0].Before[2] != nil ||
		*d.Changed[0].After[2] != "" || !slices.Equal(d.Changed[1].Columns, []int{3}) ||
		*d.Changed[1].Before[1] != "[REDACTED]" || *d.Removed[0][1] != "[REDACTED]" || *d.Inserted[0][1] != "[REDACTED]" {
		t.Fatal("masking affected key matching, NULLs or changed fields", out)
	}
	doc := readCommandHelp(t, "diff query")
	checkHelpSchema(t, doc.Forms[0].Result, out, true)
	flags := doc.Forms[0].Flags
	if !flags["from"].Required || !flags["to"].Required || !flags["key"].Required || !flags["key"].Repeatable ||
		flags["conn"] != nil || flags["mask"] == nil || *flags["limit"].Maximum != export.DisplayMaxRows {
		t.Fatal("wrong flags in diff query guide")
	}
	human, _ := run(t, "ignored", 0, append(args, "-f", diffFile(t, query), "--format=table")...)
	for _, want := range []string{`From "stage"`, `To "prod"`, "production=true", "production=false", "limit 200",
		"2 changed · 1 removed · 1 inserted · 1 unchanged", "Independent reads", `Masked columns "id" "token"`} {
		if !strings.Contains(human, want) || strings.Index(human, want) > strings.Index(human, "Change") {
			t.Fatalf("missing %q before table in %s", want, human)
		}
	}
	if !strings.Contains(human, `NULL → ""`) || !strings.Contains(human, "[REDACTED]") {
		t.Fatal(human)
	}
	for _, forbidden := range []string{"private-", a, b, "SELECT", "UNUSED_FIXTURE"} {
		if strings.Contains(out+human, forbidden) {
			t.Fatal("disclosed private values or connection details")
		}
	}
}

func TestQueryDiffPartial(t *testing.T) {
	isolatedCLI(t)
	schemaFile(t, "a", "CREATE TABLE items(id INT); INSERT INTO items VALUES(1),(4),(5)")
	schemaFile(t, "b", "CREATE TABLE items(id INT); INSERT INTO items VALUES(2),(4)")
	const query = "SELECT id FROM items ORDER BY id"
	for _, tc := range []struct {
		from, to, limit                                               string
		before, after                                                 bool
		removed, inserted, unmatchedBefore, unmatchedAfter, unchanged int
	}{
		{"a", "b", "1", true, true, 0, 0, 1, 1, 0},
		{"a", "b", "2", true, false, 1, 0, 0, 1, 1},
		{"b", "a", "2", false, true, 0, 1, 1, 0, 1},
		{"a", "b", "3", false, false, 2, 1, 0, 0, 1},
	} {
		args := []string{"diff", "query", "--from", tc.from, "--to", tc.to, "--key=id", "--mask=id", "--limit", tc.limit}
		out, _ := run(t, query, 0, args...)
		var d queryDiffResult
		if err := json.Unmarshal([]byte(out), &d); err != nil || d.BeforeTruncated != tc.before || d.AfterTruncated != tc.after ||
			d.Truncated != (tc.before || tc.after) || d.OutputTruncated || d.RowCount != d.TotalRows ||
			len(d.UnmatchedBefore) != tc.unmatchedBefore || len(d.UnmatchedAfter) != tc.unmatchedAfter ||
			len(d.Removed) != tc.removed || len(d.Inserted) != tc.inserted || d.UnchangedCount != tc.unchanged ||
			strings.Count(out, "[REDACTED]") != d.RowCount {
			t.Fatal(err, out)
		}
	}
	human, _ := run(t, query, 0, "diff", "query", "--from=a", "--to=b", "--limit=1", "--key=id", "--format=table")
	for _, want := range []string{"before truncated", "after truncated", "2 unmatched", "before only ?", "after only ?", "0 removed", "0 inserted"} {
		if !strings.Contains(human, want) {
			t.Fatal(human)
		}
	}
}

func TestQueryDiffReadFailuresAndKeys(t *testing.T) {
	isolatedCLI(t)
	schemaFile(t, "ok", "CREATE TABLE items(id TEXT); INSERT INTO items VALUES('private-data')")
	schemaFile(t, "empty", "CREATE TABLE items(id TEXT)")
	schemaFile(t, "dupe", "CREATE TABLE items(id TEXT); INSERT INTO items VALUES('private-key'),('private-key')")
	schemaFile(t, "missing", "CREATE TABLE unrelated(private_name TEXT)")
	schemaFile(t, "other", "CREATE TABLE items(private_label TEXT)")
	run(t, "", 0, "connections", "add", "broken", "--env", "PRIVATE_FIXTURE")
	t.Setenv("PRIVATE_FIXTURE", "postgres://user:private-password@private-host:bad/db")
	s := readCommandHelp(t, "diff query").ErrorSchema
	for _, tc := range []struct {
		from, to string
		status   int
		want     string
	}{
		{"ok", "missing", 1, "--to"}, {"missing", "ok", 1, "--from"},
		{"ok", "broken", 1, "--to"}, {"broken", "ok", 1, "--from"},
		{"ok", "dupe", 2, "after: duplicate key at rows 1 and 2"}, {"dupe", "ok", 2, "before: duplicate key"},
		{"ok", "other", 2, "after: missing column"}, {"other", "ok", 2, "before: key column 1 not found"},
	} {
		_, msg := run(t, "SELECT * FROM items /* private-sql */", tc.status,
			"diff", "query", "--from", tc.from, "--to", tc.to, "--key=id", "--json")
		checkHelpSchema(t, s, msg, true)
		if strings.Contains(strings.ToLower(msg), "private") || !strings.Contains(msg, tc.want) {
			t.Fatal(msg)
		}
	}
	args := []string{"diff", "query", "--from=ok", "--to=empty", "--key=id"}
	_, msg := run(t, "SELECT id, id FROM items", 2, args...)
	if !strings.Contains(msg, "duplicate column") {
		t.Fatal(msg)
	}
	for _, query := range []string{"SELECT id FROM items", "SELECT id FROM items WHERE 0"} {
		_, msg = run(t, query, 2, append(args, "--mask=private-label")...)
		if !strings.Contains(msg, "mask entry 1") || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	_, msg = run(t, "SELECT id, printf('%04200000d',1) AS v FROM items", 1, append(args, "--mask=v")...)
	if !strings.Contains(msg, "size limits") || !strings.Contains(msg, "--from") {
		t.Fatal("expected a bound on unmasked data", msg)
	}
}

func TestQueryDiffCancellation(t *testing.T) {
	isolatedCLI(t)
	schemaFile(t, "fast", "CREATE TABLE bounds(n INT); INSERT INTO bounds VALUES(2)")
	schemaFile(t, "slow", "CREATE TABLE bounds(n INT); INSERT INTO bounds VALUES(1000000000)")
	const query = "WITH RECURSIVE seq(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM seq WHERE x < (SELECT n FROM bounds)) SELECT max(x) AS id FROM seq"
	args := []string{"diff", "query", "--from=fast", "--to=slow", "--key=id", "--json"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	timer := time.AfterFunc(50*time.Millisecond, cancel)
	defer timer.Stop()
	var out, stderr bytes.Buffer
	if code := Run(ctx, "test", args, strings.NewReader(query), &out, &stderr); code != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), `"code":"cancelled"`) {
		t.Fatal(code, out.String(), stderr.String())
	}
	_, msg := run(t, query, 1, append(args, "--timeout=1ns")...)
	if !strings.Contains(msg, `"code":"timeout"`) {
		t.Fatal(msg)
	}
}

func TestQueryDiffAudit(t *testing.T) {
	isolatedCLI(t)
	schemaFile(t, "private-a", "CREATE TABLE x(id TEXT)")
	schemaFile(t, "private-b", "CREATE TABLE x(id TEXT)")
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv(audit.Environment, dir)
	run(t, "SELECT 'private-one' AS id UNION ALL SELECT 'private-two'", 0,
		"diff", "query", "--from=private-a", "--to=private-b", "--key=id", "--limit=1")
	data, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil || bytes.Contains(data, []byte("private")) || !bytes.Contains(data, []byte(`"action":"diff query"`)) ||
		!bytes.Contains(data, []byte(`"count":0,"truncated":true`)) {
		t.Fatal(err, string(data))
	}
}

func TestQueryDiffDiscovery(t *testing.T) {
	isolatedCLI(t)
	out, _ := run(t, "", 0, "--help", "--json")
	var guide struct {
		Diff struct {
			Query struct {
				ReadOnly    bool `json:"read_only"`
				MaxRows     int  `json:"max_rows"`
				MaxBytes    int  `json:"max_bytes"`
				MaxSQLBytes int  `json:"max_sql_bytes"`
			}
		}
	}
	if err := json.Unmarshal([]byte(out), &guide); err != nil || !guide.Diff.Query.ReadOnly ||
		guide.Diff.Query.MaxRows != export.DisplayMaxRows || guide.Diff.Query.MaxBytes != export.DisplayMaxBytes ||
		guide.Diff.Query.MaxSQLBytes != snapshotSQLBytes {
		t.Fatal("missing query diff bounds", err)
	}
	// A pair of paths remains an offline comparison even if the first
	// file has the same name as the new subcommand.
	t.Chdir(t.TempDir())
	if err := os.WriteFile("query", []byte(`[{"id":1}]`), 0600); err != nil {
		t.Fatal(err)
	}
	out, _ = run(t, `[{"id":1}]`, 0, "diff", "query", "-", "--key=id", "--json")
	if !strings.Contains(out, `"unchanged_count":1`) || strings.Contains(out, `"from"`) {
		t.Fatal(out)
	}
}
