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

	"github.com/lealencar/lazydb/internal/audit"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
)

// Exercise both driver bindings on the same pool. A truncated first cursor
// must still allow the second period to run to completion.
func checkBoundReportCompare(t *testing.T, driver string) {
	t.Helper()
	from, key, value := "", "item_id", "amount"
	if driver == "oracle" {
		from, key, value = " FROM SYS.DUAL", "ITEM_ID", "AMOUNT"
	}
	saveReportSQL(t, "periods", `SELECT s.item_id, CASE WHEN {{m:month}}='2026-01' THEN 1 ELSE 3 END AS amount
		FROM (SELECT 1 AS item_id`+from+` UNION ALL SELECT 2`+from+`) s
		WHERE s.item_id=1 OR ({{m:month}}='2026-01' AND {{customer:int}}=7)
		ORDER BY s.item_id`)
	args := []string{"--conn=client", "report", "compare", "periods", "--period=m", "--before=2026-01", "--after=2026-02",
		"--param=customer=7", "--key", key, "--value", value, "--json"}
	for _, limit := range []string{"1", "2"} {
		out, _ := run(t, "", 0, append(args, "--limit="+limit)...)
		var got reportCompareResult
		if err := json.Unmarshal([]byte(out), &got); err != nil || got.Driver != driver || got.AfterTruncated ||
			got.AfterRowCount != 1 || len(got.Totals) != 1 || got.Totals[0].After == nil || *got.Totals[0].After != "3" {
			t.Fatal(err, out)
		}
		total := got.Totals[0]
		if limit == "1" {
			if !got.BeforeTruncated || total.Before != nil || total.UndefinedReason != "truncated" {
				t.Fatal(out)
			}
		} else if got.Truncated || got.ChangedCount != 1 || got.RemovedCount != 1 || total.PercentageChange == nil || *total.PercentageChange != "50" {
			t.Fatal(out)
		}
	}
}

func TestReportComparePartial(t *testing.T) {
	isolatedCLI(t)
	schemaFile(t, "shop", `CREATE TABLE sales(day TEXT, sku TEXT, amount TEXT);
		INSERT INTO sales VALUES ('2026-12-01','a','1'),('2026-12-01','c','2'),('2026-12-01','d','3'),
			('2026-12-02','b','3'),('2026-12-02','c','4');`)
	saveReportSQL(t, "sales", "SELECT sku, amount FROM sales WHERE day={{day:date}} ORDER BY sku")
	base := []string{"--conn=shop", "report", "compare", "sales", "--period=day", "--key=sku", "--value=amount"}
	for _, tc := range []struct {
		before, after, limit                                     string
		bt, at                                                   bool
		added, removed, changed, unmatchedBefore, unmatchedAfter int
	}{
		{"01", "02", "1", true, true, 0, 0, 0, 1, 1},
		{"01", "02", "2", true, false, 0, 1, 1, 0, 1},
		{"02", "01", "2", false, true, 1, 0, 1, 1, 0},
		{"01", "02", "3", false, false, 1, 2, 1, 0, 0},
	} {
		args := slices.Concat(base, []string{"--before=2026-12-" + tc.before, "--after=2026-12-" + tc.after, "--limit=" + tc.limit})
		out, _ := run(t, "", 0, args...)
		var got reportCompareResult
		if err := json.Unmarshal([]byte(out), &got); err != nil || got.Truncated != (tc.bt || tc.at) ||
			got.BeforeTruncated != tc.bt || got.AfterTruncated != tc.at || got.AddedCount != tc.added || got.RemovedCount != tc.removed ||
			got.ChangedCount != tc.changed || got.UnmatchedBeforeCount != tc.unmatchedBefore || got.UnmatchedAfterCount != tc.unmatchedAfter {
			t.Fatal(err, out)
		}
		total := got.Totals[0]
		if (total.Before == nil) != tc.bt || (total.After == nil) != tc.at || got.Truncated && (total.Difference != nil ||
			total.AbsoluteDifference != nil || total.PercentageChange != nil || total.UndefinedReason != "truncated") {
			t.Fatal(out)
		}
		if tc.bt && tc.at {
			human, _ := run(t, "", 0, append(args, "--format=table")...)
			for _, want := range []string{"Partial counts", "before truncated=true", "after truncated=true", "1 unmatched before · 1 unmatched after", "0 added · 0 removed"} {
				if !strings.Contains(human, want) {
					t.Fatal(human)
				}
			}
		}
	}
}

func TestReportCompareValidation(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	saveReportSQL(t, "sales", "SELECT {{month:month}}, {{n:int}}, {{tag:text}}")
	path, _ := config.Path()
	if err := os.WriteFile(path, []byte("private invalid config"), 0600); err != nil {
		t.Fatal(err)
	}
	base := []string{"--json", "report", "compare", "sales", "--conn=shop", "--period=month", "--before=2026-01",
		"--after=2026-02", "--param=n=4", "--param=tag=private", "--key=id", "--value=amount"}
	invalid := func(args ...string) {
		t.Helper()
		_, msg := run(t, "", 2, args...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	for i := 3; i < len(base); i++ {
		invalid(slices.Delete(slices.Clone(base), i, i+1)...)
	}
	for i, arg := range map[int]string{3: "../private", 4: "--conn=", 5: "--period=tag", 6: "--before=private", 7: "--after=2026-13", 8: "--param=n=private", 10: "--key=amount", 11: "--value="} {
		args := slices.Clone(base)
		args[i] = arg
		invalid(args...)
	}
	identical := slices.Clone(base)
	identical[7] = "--after=2026-01"
	invalid(identical...)
	for _, arg := range []string{"--period=n", "--before=2026-01", "--after=2026-03", "--conn=other", "--param=month=2026-01", "--param=n=5",
		"--param=private=x", "--key=id", "--value=amount", "--value=" + strings.Repeat("x", export.DisplayMaxLabelBytes+1), "--format=table",
		"--limit=0", "--limit=501", "--timeout=0s", "--file=-", "--csv=private", "--output-dir=private", "--dry-run",
		"--preset=private", "--demo", "--sqlite=private", "--dsn=private", "--mask=", "--mask-suggested", "--suggest-masks", "extra"} {
		invalid(append(base, arg)...)
	}
	for _, flag := range []string{"--period=x", "--before=x", "--after=x", "--value=x"} {
		invalid("report", "preview", "sales", "--demo", flag, "--json")
		invalid("query", "--demo", "SELECT 1", flag, "--json")
		invalid(flag, "--json")
	}
	_, msg := run(t, "", 1, base...)
	if !strings.Contains(msg, "target") || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
}

func TestReportCompareFailures(t *testing.T) {
	reportMaskProfiles(t)
	args := []string{"--json", "--conn=reader", "report", "compare", "orders", "--period=m", "--before=2026-01", "--after=2026-02", "--key=id", "--value=n"}
	for _, tc := range []struct {
		sql  string
		code int
		want string
	}{
		{"SELECT 'private-key' AS id, 1 AS n, {{m:month}} AS email UNION ALL SELECT 'private-key',2,NULL WHERE {{m:month}}='2026-02'", 2, "after: duplicate key at rows 1 and 2"},
		{"SELECT 1 AS id, 1 AS n, {{m:month}} AS email UNION ALL SELECT 1,2,NULL", 2, "before: duplicate key"},
		{"SELECT 1 AS id, 'private-number' AS n, {{m:month}} AS email", 2, "expected a decimal"},
		{"SELECT 1 AS id, CAST('12' AS BLOB) AS n, {{m:month}} AS email", 2, "binary cell"},
		{"SELECT 1 AS id, 1 AS n, 2 AS n, {{m:month}} AS email", 2, "--value column 1"},
		{"SELECT 1 AS id, {{m:month}} AS email WHERE 0", 2, "--value column 1"},
		{"SELECT 1 AS id, {{m:month}} AS n WHERE 0", 2, "mask entry 1"},
		{"SELECT 1 AS id, CASE WHEN {{m:month}}='2026-02' THEN abs(-9223372036854775808) ELSE 1 END AS n, NULL AS email", 1, "after:"},
		{"SELECT 1 AS id, 1 AS n, printf('%04200000d',1) AS email, {{m:month}} AS m", 1, "size limits"},
		{"DELETE FROM orders WHERE status={{m:month}}", 1, "read-only"},
		{"SELECT {{m:month}}; SELECT 1", 1, "read-only"},
		{"SELECT {{m:month}} FROM private_table", 1, "before:"},
	} {
		saveReportSQL(t, "orders", tc.sql)
		_, msg := run(t, "", tc.code, args...)
		if !strings.Contains(msg, tc.want) || strings.Contains(msg, "private") || strings.Contains(msg, "SELECT") {
			t.Fatal(msg)
		}
	}
	saveReportSQL(t, "orders", "SELECT 1 AS id, 1 AS n, 2 AS email, {{m:month}} AS tag WHERE 0")
	for _, flag := range []string{"--key=email", "--value=email", "--mask= N "} {
		_, msg := run(t, "", 2, append(args, flag)...)
		if !strings.Contains(msg, "is masked") || strings.Contains(msg, "email") {
			t.Fatal(msg)
		}
	}
	_, msg := run(t, "", 1, append(args, "--timeout=1ns")...)
	if !strings.Contains(msg, `"code":"timeout"`) {
		t.Fatal(msg)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out, stderr bytes.Buffer
	if code := Run(ctx, "test", args, nil, &out, &stderr); code != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), `"code":"cancelled"`) {
		t.Fatal(code, out.String(), stderr.String())
	}
}

func TestReportCompareDiscoveryAndAudit(t *testing.T) {
	reportMaskProfiles(t)
	saveReportSQL(t, "orders", "SELECT 'private' AS id, 1 AS n, {{m:month}} AS email UNION ALL SELECT 'other',2,NULL")
	doc := readCommandHelp(t, "report compare")
	flags := doc.Forms[0].Flags
	for _, name := range []string{"conn", "period", "before", "after", "key", "value"} {
		if !flags[name].Required {
			t.Fatal("missing required flag", name)
		}
	}
	if !flags["key"].Repeatable || !flags["value"].Repeatable || !flags["param"].Repeatable || flags["limit"].Default != "200" || *flags["limit"].Maximum != export.DisplayMaxRows || flags["demo"] != nil || flags["csv"] != nil || flags["file"] != nil || flags["preset"] != nil {
		t.Fatal("invalid comparison flags")
	}
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv(audit.Environment, dir)
	out, _ := run(t, "", 0, "--conn=acme/prod", "report", "compare", "orders", "--period=m", "--before=2026-01", "--after=2026-02", "--key=id", "--value=n", "--limit=1")
	checkHelpSchema(t, doc.Forms[0].Result, out, true)
	data, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil || !bytes.Contains(data, []byte(`"action":"report compare","profile":"profile:`)) || !bytes.Contains(data, []byte(`"count":0,"truncated":true`)) {
		t.Fatal(err, string(data))
	}
	for _, forbidden := range []string{"private", "reader", "acme", "orders", "email"} {
		if bytes.Contains(data, []byte(forbidden)) {
			t.Fatal("sensitive comparison metadata in audit", string(data))
		}
	}
}
