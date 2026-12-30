package cli

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/audit"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/testutil"
)

func readDeliveredZIP(t *testing.T, out string) (export.DeliveryReceipt, map[string]string) {
	t.Helper()
	checkHelpSchema(t, readCommandHelp(t, "report deliver").Forms[0].Result, out, true)
	var result export.DeliveryReceipt
	if err := json.Unmarshal([]byte(out), &result); err != nil || !result.Verified || result.Truncated || result.Metadata.Completeness != "complete" {
		t.Fatal(err, out)
	}
	raw, err := os.ReadFile(result.ZIP)
	if err != nil || result.SizeBytes != int64(len(raw)) || result.SHA256 != fmt.Sprintf("%x", sha256.Sum256(raw)) {
		t.Fatal("wrong ZIP digest", err)
	}
	info, err := os.Stat(result.ZIP)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("expected a private archive", err)
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(z.File) != len(result.Files)+2 || z.Comment != "" {
		t.Fatal("invalid archive or unexpected entries", err)
	}
	contents := make(map[string]string)
	for _, entry := range z.File {
		f, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil || entry.Comment != "" || len(entry.Extra) != 0 {
			t.Fatal(entry.Name, err)
		}
		contents[entry.Name] = string(data)
	}
	for _, file := range append(slices.Clone(result.Files), result.Summary) {
		data, ok := contents[file.Name]
		if !ok || int64(len(data)) != file.SizeBytes || file.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(data))) {
			t.Fatal("packaged bytes differ from receipt", file.Name)
		}
	}
	inventory, err := json.Marshal(result.BundleInventory)
	if err != nil || contents["inventory.json"] != string(inventory)+"\n" || contents["summary.txt"] != result.SummaryText()+result.ComparisonText() {
		t.Fatal("wrong inventory or summary", err)
	}
	return result, contents
}

func TestReportDeliverSingleRead(t *testing.T) {
	dir := clientThemes(t)
	t.Chdir(testutil.RealTempDir(t))
	logDir := filepath.Join(t.TempDir(), "audit")
	t.Setenv(audit.Environment, logDir)
	saveReportSQL(t, "orders", fmt.Sprintf("SELECT {{id:int}} AS id, lazydb_report_fault('%s') AS email, {{note:text}} AS note /* private_sql */", t.Name()))
	calls := 0
	reportFaults.Store(t.Name(), func() error { calls++; return nil })
	defer reportFaults.Delete(t.Name())
	contract := saveContract(t, `{"version":1,"min_rows":1,"columns":[
		{"label":"id","types":["integer"],"nullable":false},
		{"label":"email","types":["text"],"nullable":false},
		{"label":"note","types":["text"],"nullable":false}]}`)
	args := []string{"--conn=acme/prod", "report", "deliver", "orders", "--param=id=17", "--param=note=private_note",
		"--mask=NOTE", "--require-mask=1", "--require-mask=2", "--contract", contract, "--output-format=html", "--output-format=csv", "--json"}
	out, _ := run(t, "", 0, append(args, "--zip=private.zip")...)
	r, files := readDeliveredZIP(t, out)
	if calls != 1 || r.RowCount != 1 || !slices.Equal(r.Metadata.MaskedColumns, []int{1, 2}) ||
		len(r.Files) != 2 || files["report.csv"] != "\"id\",\"email\",\"note\"\n\"17\",\"[REDACTED]\",\"[REDACTED]\"\n" ||
		!strings.Contains(files["report.html"], "Mar &amp; Sol") || strings.Count(files["report.html"], "[REDACTED]") != 2 {
		t.Fatal("expected the same masked row in both formats", calls, out)
	}
	for name, body := range files {
		for _, bad := range []string{"private", "SELECT", "acme/prod", "MASK_TEST_URL", "manifest", ".lazydb-", dir} {
			if strings.Contains(body+name, bad) {
				t.Fatalf("unexpected private field in %s", name)
			}
		}
	}
	log, err := os.ReadFile(filepath.Join(logDir, "audit.jsonl"))
	if err != nil || !bytes.Contains(log, []byte(`"action":"report deliver","profile":"profile:`)) ||
		!bytes.Contains(log, []byte(`"count":1,"truncated":false`)) || bytes.Contains(log, []byte("private")) {
		t.Fatal("unexpected audit metadata", err, string(log))
	}
	run(t, "", 1, append(args, "--zip=private.zip")...)
	if calls != 1 {
		t.Fatal("reran the query for an occupied destination")
	}
	out, _ = run(t, "", 0, append(args, "--zip=override.zip", "--report-theme", filepath.Join(dir, "override.json"), "--title=Delivered")...)
	_, files = readDeliveredZIP(t, out)
	if !strings.Contains(files["report.html"], "Flag brand") || !strings.Contains(files["report.html"], "Delivered") || strings.Contains(files["report.html"], "Mar &amp; Sol") {
		t.Fatal("explicit theme or title ignored")
	}
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 2 {
		t.Fatal("unexpected staging files", entries, err)
	}
}

func TestReportDeliverPreviousPeriod(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(testutil.RealTempDir(t))
	for _, tc := range []struct{ kind, previous, current string }{
		{"month", "2025-12", "2026-01"}, {"date", "2024-02-29", "2024-03-01"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			saveReportSQL(t, "orders", fmt.Sprintf(`WITH sales(p,sku,variant,amount,qty) AS (VALUES
				('%s','A',1,'0.10',0),('%s','A',2,'0.20',0),('%s','previous-key',1,'0.70',0),
				('%s','A',1,'0.30',2),('%s','A',2,'0.20',0),('%s','current-key',1,'1.00',2))
				SELECT sku, variant, amount, qty, CASE WHEN variant=2 THEN lazydb_report_fault('%s') END AS email
				FROM sales WHERE p={{m:%s}} AND {{m:%s}}=p AND {{customer:int}}=7 ORDER BY sku, variant`,
				tc.previous, tc.previous, tc.previous, tc.current, tc.current, tc.current, t.Name(), tc.kind, tc.kind))
			calls := 0
			reportFaults.Store(t.Name(), func() error { calls++; return nil })
			defer reportFaults.Delete(t.Name())
			args := []string{"--conn=reader", "report", "deliver", "orders", "--period=m", "--param=m=" + tc.current,
				"--param=customer=7", "--key=sku", "--key=variant", "--value=amount", "--value=qty",
				"--output-format=csv", "--output-format=html", "--zip=" + tc.kind + ".zip"}
			out, _ := run(t, "", 0, args...)
			r, files := readDeliveredZIP(t, out)
			c := r.Comparison
			if calls != 2 || c == nil || c.Truncated || c.AddedCount != 1 || c.RemovedCount != 1 || c.UnchangedCount != 1 ||
				c.ChangedCount != 1 || len(c.Totals) != 2 || *c.Totals[0].Difference != "0.5" || *c.Totals[0].PercentageChange != "50" ||
				c.Totals[1].PercentageChange != nil || c.Totals[1].UndefinedReason != "zero_baseline" ||
				r.Metadata.Limit != defaultLimit || r.ReadTiming != export.DeliveryTiming {
				t.Fatal(calls, out)
			}
			for _, name := range []string{"report.csv", "report.html"} {
				if !strings.Contains(files[name], "current-key") || strings.Contains(files[name], "previous-key") || strings.Contains(files[name], "private_value") {
					t.Fatal("incorrect period or missing mask", name)
				}
			}
			summary := files["summary.txt"]
			if !strings.Contains(summary, "extra independent read") || !strings.Contains(summary, "change 0.5") ||
				!strings.Contains(summary, "zero baseline") || strings.Contains(summary+out, "-key") || strings.Contains(summary+out, tc.current) {
				t.Fatal(summary, out)
			}
		})
	}
}

func TestReportDeliverPlanAndDiscovery(t *testing.T) {
	isolatedReportPlan(t)
	doc := readCommandHelp(t, "report deliver")
	form := doc.Forms[0]
	flags := form.Flags
	if !flags["output-format"].Required || !flags["output-format"].Repeatable || !slices.Equal(flags["output-format"].Enum, reportFormats) ||
		!slices.Equal(flags["format"].Enum, []string{"json", "table"}) || !flags["zip"].Required || flags["csv"] != nil ||
		flags["file"] != nil || flags["before"] != nil || !slices.Equal(form.ExactlyOne, []string{"conn", "dsn", "sqlite", "demo"}) {
		t.Fatal("incorrect delivery help")
	}
	guide, _ := run(t, "", 0, "--help", "--json")
	if !strings.Contains(guide, `"deliver":{`) || !strings.Contains(guide, export.DeliveryTiming) {
		t.Fatal("missing delivery guide")
	}
	args := []string{"report", "deliver", "private_report", "--conn=private_profile", "--param=private_n=7", "--param=private_date=2024-02-29",
		"--period=private_date", "--key=private_key", "--value=private_total", "--mask=private_mask", "--mask-suggested", "--require-mask=0",
		"--contract", saveContract(t, idContract), "--output-format=html", "--output-format=csv", "--zip=private_missing/private.zip", "--dry-run"}
	out, _ := run(t, "", 0, args...)
	checkHelpSchema(t, form.Result, out, true)
	plan := readReportPlan(t, out)
	if plan.Destination != "zip" || !slices.Equal(plan.Formats, []string{"csv", "html"}) || plan.ReadTiming != export.DeliveryTiming ||
		plan.ParameterCount != 2 || plan.MaskCount != 1 || plan.Limit != defaultLimit || !slices.Contains(plan.Verified, "previous_period_binding") {
		t.Fatal(out)
	}
	for _, want := range []string{"client_report_theme", "required_profile_masks", "result_contract", "required_mask_positions", "suggested_masks", "completeness", "manifest_verification", "packaged_bytes"} {
		if !slices.Contains(plan.Deferred, want) {
			t.Fatal(want, out)
		}
	}
	human, _ := run(t, "", 0, append(args, "--format=table")...)
	if !strings.Contains(human, "extra independent read") || strings.Contains(human, "private") {
		t.Fatal(human)
	}
}

func TestReportDeliverInvalidOptions(t *testing.T) {
	isolatedReportPlan(t)
	base := []string{"report", "deliver", "private_report", "--json", "--demo", "--param=private_n=7", "--param=private_date=2024-03-01", "--output-format=html", "--zip=private.zip"}
	for i := 4; i < len(base); i++ {
		checkPlanError(t, append(slices.Delete(slices.Clone(base), i, i+1), "--dry-run")...)
	}
	for _, extra := range [][]string{
		{"--demo"}, {"--conn=other"}, {"--demo=false"}, {"--dsn=private"}, {"--sqlite=private"}, {"extra"},
		{"--output-dir=private"}, {"--output-format=html"}, {"--output-format=csv,html"}, {"--output-format=zip"},
		{"--csv=private"}, {"--file=private"}, {"--manifest=private"}, {"--include=private"}, {"--receipt=private"}, {"--reviewed-status=unknown"},
		{"--chart=auto"}, {"--suggest-masks"}, {"--preset=private"}, {"--zip=other.zip"}, {"--param=private_n=9"},
		{"--format=csv"}, {"--format=table"}, {"--limit=0"}, {"--timeout=0s"}, {"--require-complete=false"}, {"--require-mask=0", "--require-mask=0"},
		{"--before=2024-01-01"}, {"--after=2024-01-01"}, {"--period=private_date"}, {"--key=sku", "--value=n"},
		{"--period=private_n", "--key=sku", "--value=n"}, {"--period=private_date", "--key=sku", "--value=sku"},
		{"--period=private_date", "--key=sku", "--value=n", "--limit=501"}, {"--period=private_date", "--key=sku", "--key=sku", "--value=n"},
		{"--title", "--mask=private"}, {"--title", "--dry-run"},
	} {
		checkPlanError(t, slices.Concat(base, []string{"--dry-run"}, extra)...)
	}
	for _, path := range []string{"", "-", "private.csv", "https://example.invalid/private.zip", "../private.zip", "//private/share.zip"} {
		checkPlanError(t, append(slices.Clone(base[:len(base)-1]), "--zip="+path, "--dry-run")...)
	}
}

func TestReportDeliverFailures(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(testutil.RealTempDir(t))
	args := []string{"--conn=reader", "report", "deliver", "orders", "--zip=private.zip", "--output-format=csv", "--output-format=html", "--json"}
	comparison := []string{"--period=m", "--param=m=2026-02", "--key=id", "--value=n"}
	for _, tc := range []struct {
		sql, code string
		flags     []string
	}{
		{"SELECT 1 AS id WHERE 0", "invalid_input", nil},
		{"SELECT 'private' AS email", "invalid_input", []string{"--mask=absent"}},
		{"SELECT 'private' AS email, 1 AS id", "export_unverified", []string{"--require-mask=1"}},
		{"SELECT id, 1 AS email FROM orders", "export_incomplete", []string{"--limit=1"}},
		{"SELECT * FROM private_sql", "operation_failed", nil},
		{"SELECT 1 AS id,1 AS n,2 AS n,{{m:month}} AS email", "invalid_input", comparison},
		{"SELECT 1 AS id,1 AS n,{{m:month}} AS email UNION ALL SELECT 1,2,NULL", "invalid_input", comparison},
		{"SELECT 1 AS id,'private' AS n,{{m:month}} AS email", "invalid_input", comparison},
		{"SELECT 1 AS id,1 AS n,{{m:month}} AS email", "invalid_input", append(slices.Clone(comparison), "--mask=n")},
		{"SELECT 1 AS id,1 AS n,{{m:month}} AS email", "invalid_input", append(slices.Clone(comparison), "--key=email")},
		{"SELECT 1 AS id,1 AS n,{{m:month}} AS email UNION ALL SELECT 2,2,NULL WHERE {{m:month}}='2026-01'", "export_incomplete", append(slices.Clone(comparison), "--limit=1")},
	} {
		saveReportSQL(t, "orders", tc.sql)
		_, msg := run(t, "", 1, slices.Concat(args, tc.flags)...)
		if !strings.Contains(msg, `"code":"`+tc.code+`"`) || strings.Contains(msg, "private") || strings.Contains(msg, "SELECT") {
			t.Fatal(tc.sql, msg)
		}
		if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
			t.Fatal("leftover files", entries, err)
		}
	}
	saveReportSQL(t, "orders", "SELECT 'private' AS email")
	_, msg := run(t, "", 1, append(args, "--contract", saveContract(t, idContract))...)
	checkContractFailure(t, "report deliver", msg, "label", 1, 0)
	var stdout brokenReceipt
	var stderr bytes.Buffer
	if code := Run(t.Context(), "test", args, nil, &stdout, &stderr); code != 1 || stdout.Len() == 0 {
		t.Fatal("expected a receipt write failure", code, stderr.String())
	}
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
		t.Fatal("failed receipt left files", entries, err)
	}
}

func TestDeliveryReviewDiscovery(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(testutil.RealTempDir(t))
	saveReportSQL(t, "orders", "SELECT 'private' AS email")
	args := []string{"report", "deliver", "orders", "--conn=acme/prod", "--output-format=csv", "--zip=review.zip", "--review", "--json"}
	run(t, "publish\n", 2, args...)
	run(t, "", 2, "--demo", "query", "SELECT 1", "--review")
	run(t, "", 2, append(args, "--dry-run", "--output-format=pdf")...)
	run(t, "", 2, append(args, "--dry-run", "--review")...)
	run(t, "", 2, append(args, "--dry-run", "--yes")...)
	doc := readCommandHelp(t, "report deliver")
	out, _ := run(t, "", 0, append(args, "--dry-run")...)
	checkHelpSchema(t, doc.Forms[0].Result, out, true)
	if doc.Forms[0].Flags["review"] == nil || !strings.Contains(out, "terminal_review") || strings.Contains(out, "private") {
		t.Fatal("incorrect offline review help", out)
	}
	if files, err := os.ReadDir("."); err != nil || len(files) != 0 {
		t.Fatal("unexpected staging", files, err)
	}
}
