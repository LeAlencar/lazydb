package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/sshtunnel"
	"github.com/lealencar/lazydb/internal/testutil"
	"github.com/lealencar/lazydb/internal/tui/components/connmanager"
	"github.com/zalando/go-keyring"
)

func run(t *testing.T, input string, wantCode int, args ...string) (string, string) {
	t.Helper()
	var out, stderr bytes.Buffer
	code := Run(t.Context(), "test", args, strings.NewReader(input), &out, &stderr)
	if code != wantCode || (code != 0 && out.Len() != 0) || (code == 0 && stderr.Len() != 0) {
		t.Fatalf("%v: status %d, stdout %q, stderr %q", args, code, out.String(), stderr.String())
	}
	return out.String(), stderr.String()
}

func TestOfflineCLI(t *testing.T) {
	t.Setenv("LAZYDB_DSN", "invalid")
	out, _ := run(t, "", 0, "--help", "--json")
	var guide struct {
		Commands []command
		Flags    map[string]any
		ReadOnly bool `json:"query_read_only"`
	}
	if err := json.Unmarshal([]byte(out), &guide); err != nil || len(guide.Commands) != len(commands) || !guide.ReadOnly || guide.Flags["limit"] == nil {
		t.Fatalf("invalid guide %v, %s", err, out)
	}
	out, _ = run(t, "", 0, "--version")
	if out != "lazydb test\n" {
		t.Fatal(out)
	}
	sql := "SELECT 'São Paulo'\nFROM customers"
	file := filepath.Join(t.TempDir(), "file.sql")
	if err := os.WriteFile(file, []byte(sql), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"sql", "-f", file}, {"sql"}, {"sql", sql}} {
		out, _ = run(t, sql, 0, args...)
		if out != "1 │ SELECT 'São Paulo'\n2 │ FROM customers\n" {
			t.Fatal(out)
		}
	}
}

func TestDeliveryQualityCLI(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(testutil.RealTempDir(t))
	saveReportSQL(t, "orders", "SELECT 1 AS id UNION ALL SELECT 2")
	doc := readCommandHelp(t, "report deliver")
	guide, _ := run(t, "", 0, "--help", "--json")
	for _, flag := range qualityFlags {
		f := doc.Forms[0].Flags[flag]
		if f == nil || f.Minimum == nil || *f.Minimum != 0 || f.Default != "" || !strings.Contains(guide, flag) {
			t.Fatal(flag)
		}
		for _, shell := range []string{"bash", "fish", "zsh"} {
			script, err := completion(shell)
			if err != nil || !strings.Contains(script, flag) {
				t.Fatal(shell, flag, err)
			}
		}
	}
	base := []string{"report", "deliver", "orders", "--output-format=csv", "--zip=private.zip", "--json"}
	for _, extra := range [][]string{
		{"--demo", "--min-rows=-1"}, {"--demo", "--min-rows=2", "--max-rows=1"}, {"--demo", "--max-rows=private"},
		{"--demo", "--max-rows=1", "--max-rows=2"}, {"--demo", "--max-drop-percent=10", "--delivery-id=test"},
		{"--conn=reader", "--max-rise-percent=0"}, {"--conn=reader", "--max-drop-percent=101", "--delivery-id=test"},
		{"--conn=reader", "--max-drop-percent=10", "--delivery-id=private/id"}, {"--conn=reader", "--delivery-id=test"},
		{"--demo", "--mask", "--max-rows=1"},
	} {
		_, msg := run(t, "", 2, slices.Concat(base, extra)...)
		if strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	run(t, "", 2, "--demo", "query", "SELECT 1", "--max-rows=0")
	out, _ := run(t, "", 0, append(base, "--conn=reader", "--delivery-id=test", "--max-drop-percent=10", "--dry-run")...)
	plan := readReportPlan(t, out)
	if !slices.Contains(plan.Deferred, "compatible_baseline") || !slices.Contains(plan.Verified, "quality_thresholds") {
		t.Fatal(out)
	}
	_, msg := run(t, "", 1, append(base, "--demo", "--limit=1", "--max-rows=1")...)
	if !strings.Contains(msg, "export_incomplete") {
		t.Fatal(msg)
	}
	_, msg = run(t, "", 1, append(base, "--demo", "--max-rows=1")...)
	if !strings.Contains(msg, `"quality_rule":"max_rows"`) {
		t.Fatal(msg)
	}
	run(t, "", 0, append(base, "--demo", "--min-rows=2", "--max-rows=02")...)
}

func TestReceiptTrendCLI(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(t.TempDir())
	guide, _ := run(t, "", 0, "--help", "--json")
	for _, item := range []string{"receipts trend", "delivery-id", "window", "warn-rows", "warn-percent"} {
		if !strings.Contains(guide, `"`+item+`"`) {
			t.Fatal("missing global help", item)
		}
	}
	doc := readCommandHelp(t, "receipts trend")
	flags := doc.Forms[0].Flags
	if !flags["conn"].Required || *flags["window"].Minimum != 3 || *flags["window"].Maximum != 30 ||
		flags["window"].Default != "5" || flags["warn-percent"].Default != "25" || flags["warn-rows"].Default != "0" ||
		flags["dsn"] != nil || flags["limit"] != nil || flags["delivery-id"] != nil {
		t.Fatal("incorrect trend discovery")
	}
	if requires := readCommandHelp(t, "report run").Forms[0].Flags["delivery-id"].Requires; !slices.Equal(requires, []string{"conn", "keep-receipts"}) {
		t.Fatal("missing delivery requirements", requires)
	}
	for _, args := range [][]string{
		{"receipts", "trend", "orders"}, {"receipts", "trend", "--conn", "reader"},
		{"receipts", "trend", "private/path", "--conn", "reader"}, {"receipts", "trend", "orders", "--conn", "private/profile"},
		{"receipts", "trend", "orders", "--conn", "reader", "--demo"}, {"receipts", "trend", "orders", "--conn", "reader", "--param", "private=value"},
		{"receipts", "trend", "orders", "--conn", "reader", "--window", "2"}, {"receipts", "trend", "orders", "--conn", "reader", "--window", "31"},
		{"receipts", "trend", "orders", "--conn", "reader", "--warn-percent", "-1"}, {"receipts", "trend", "orders", "--conn", "reader", "--warn-rows", "-1"},
		{"receipts", "trend", "orders", "--conn", "reader", "--warn-rows", "private"}, {"receipts", "trend", "orders", "--conn", "reader", "--window", "5", "--window", "6"},
		{"--warn-rows", "private", "receipts", "trend", "orders", "--conn", "reader"},
		{"receipts", "list", "--window", "5"}, {"receipts", "trend", "orders", "--conn", "reader", "--format", "csv"},
		{"report", "run", "orders", "--conn", "reader", "--csv", "out", "--delivery-id", "private"},
		{"report", "run", "orders", "--demo", "--csv", "out", "--keep-receipts", "5", "--delivery-id", "private"},
		{"report", "run", "orders", "--conn", "reader", "--csv", "out", "--keep-receipts", "5", "--delivery-id", "private/path"},
		{"report", "--conn", "reader", "--csv", "out", "--keep-receipts", "5", "--delivery-id", "private"},
		{"query", "--demo", "--warn-rows", "1"}, {"query", "--demo", "--window", "5"}, {"query", "--demo", "--warn-percent", "10"},
	} {
		_, msg := run(t, "", 2, append(args, "--json")...)
		checkHelpSchema(t, doc.ErrorSchema, msg, true)
		if strings.Contains(msg, "private") {
			t.Fatalf("unexpected input in error %s", msg)
		}
	}
	out, _ := run(t, "", 0, "receipts", "trend", "orders", "--conn", "reader", "--format", "table")
	if !strings.Contains(out, "No retained receipts") {
		t.Fatal(out)
	}
	for _, path := range []string{receiptDir(t), filepath.Join(filepath.Dir(receiptDir(t)), receiptKey)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("offline trend created storage")
		}
	}
}

func TestDraftCLI(t *testing.T) {
	isolatedCLI(t)
	doc := readCommandHelp(t, "draft")
	form := doc.Forms[0]
	if !slices.Equal(form.ExactlyOne, []string{"demo", "conn"}) || !slices.Equal(form.Outputs, []string{"terminal"}) ||
		len(form.Flags) != 3 || form.Flags["file"].Shorthand != "f" || form.Result != nil {
		t.Fatal("draft must describe only the editor's explicit targets and input")
	}
	out, _ := run(t, "", 0, "--help")
	if !strings.Contains(out, "draft (--demo | --conn NAME) [-f PATH]") {
		t.Fatal("draft missing from terminal help")
	}
	for _, args := range [][]string{
		{"draft"}, {"draft", "--demo=false"}, {"--conn=", "draft"}, {"draft", "--conn", " "},
		{"draft", "--dsn", "private"}, {"draft", "--sqlite", "private"},
		{"draft", "--demo", "--conn", "private"}, {"draft", "--demo=false", "--conn", "private"},
		{"--demo", "draft", "--demo"}, {"draft", "--conn", "one", "--conn", "two"},
		{"draft", "--demo", "--file="}, {"draft", "--demo", "-f", "-", "--file", "private"},
		{"draft", "--demo", "SELECT 'private'"}, {"draft", "--demo", "--yes"},
		{"draft", "--demo", "--format", "table"}, {"draft", "--demo", "--json"},
		{"draft", "--demo=private"}, {"--demo=private", "draft"}, {"draft", "--private"},
	} {
		_, diagnostic := run(t, "SELECT 'private'", 2, args...)
		checkHelpSchema(t, doc.ErrorSchema, diagnostic, true)
		if !strings.Contains(diagnostic, errDraftUsage.Error()) || strings.Contains(diagnostic, "private") {
			t.Fatalf("%v: unsafe or unexpected usage error %s", args, diagnostic)
		}
	}
	for _, args := range [][]string{{"--demo", "draft"}, {"draft", "--demo", "-f", "-"}, {"draft", "--conn", "private", "-f", "private"}} {
		var stdout, stderr bytes.Buffer
		in := strings.NewReader("SELECT 'private'")
		if code := Run(t.Context(), "test", args, in, &stdout, &stderr); code != 2 || stdout.Len() != 0 || in.Size() != int64(in.Len()) ||
			!strings.Contains(stderr.String(), "terminal output") || strings.Contains(stderr.String(), "private") {
			t.Fatalf("non-interactive draft with %v: %d %q %q", args, code, &stdout, &stderr)
		}
	}
}

// A partial batch is a result and an error. Keep the receipt parseable on
// stdout even though the command returns 1 and a diagnostic on stderr.
func TestBatchReportCLI(t *testing.T) {
	reportMaskProfiles(t)
	saveReportSQL(t, "orders", "SELECT {{note:text}} AS email FROM orders")
	args := []string{"batch", "report", "orders", "--clients", "acme,beta", "--param", "note=private_value",
		"--output-dir", t.TempDir(), "--output-format", "csv", "--json"}
	var out, stderr bytes.Buffer
	code := Run(t.Context(), "test", args, nil, &out, &stderr)
	if code != 1 || strings.Contains(out.String()+stderr.String(), "private_value") {
		t.Fatalf("unexpected partial failure %d: %s %s", code, out.String(), stderr.String())
	}
	doc := readCommandHelp(t, "batch report")
	checkHelpSchema(t, doc.Forms[0].Result, out.String(), true)
	checkHelpSchema(t, doc.Forms[0].Result, strings.Replace(out.String(), `"status":"failed"`, `"status":"unknown"`, 1), false)
	checkHelpSchema(t, doc.ErrorSchema, stderr.String(), true)
	var got batchResult
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Succeeded != 1 || got.Failed != 1 ||
		got.Targets[0].Receipt.RowCount != 7 || got.Targets[1].ErrorCode != "invalid_input" || got.Targets[1].Receipt != nil {
		t.Fatal(out.String(), err)
	}
	checkCLIRecovery(t, stderr.String(), "inspect_batch")
	raw, err := os.ReadFile(got.Manifest)
	if err != nil || bytes.Contains(raw, []byte(`"recovery"`)) || bytes.Contains(out.Bytes(), []byte(`"recovery"`)) {
		t.Fatal("recovery must not change the batch receipt or canonical manifest")
	}
}

func TestBatchCheckCLI(t *testing.T) {
	isolatedCLI(t)
	schemaFile(t, "north-dev", "CREATE TABLE Sales(Amount INT, Email TEXT DEFAULT 'private_default'); INSERT INTO Sales VALUES(1, 'private_row')")
	schemaFile(t, "south-dev", "CREATE TABLE Sales(Amount INT)")
	schemaFile(t, "west-dev", "CREATE TABLE sales(Amount INT, Email TEXT)")
	schemaFile(t, "east-dev", "CREATE TABLE Sales(Amount TEXT, email TEXT)")
	for _, client := range []string{"north", "south", "west", "east"} {
		run(t, "", 0, "clients", "add", client, "--profile", client+"-dev")
	}
	t.Setenv("CHECK_PRIVATE_URL", "")
	run(t, "", 0, "connections", "add", "offline", "--env", "CHECK_PRIVATE_URL")
	saveBatchRequirements(t, "sales", "SELECT lazydb_report_fault('private_check'), Email, Amount FROM Sales", batchSalesRequirements)
	reportFaults.Store("private_check", func() error { t.Error("ran the report"); return nil })
	defer reportFaults.Delete("private_check")
	doc := readCommandHelp(t, "batch check")
	flags := doc.Forms[0].Flags
	if flags["param"] != nil || flags["dry-run"] != nil || flags["limit"] != nil || flags["target"] == nil || !flags["target"].Repeatable {
		t.Fatal("invalid batch check flags")
	}
	args := []string{"batch", "check", "sales", "--clients", "north,south,west,east", "--target", "offline", "--concurrency", "2"}
	var out, stderr bytes.Buffer
	if Run(t.Context(), "test", append(args, "--json"), nil, &out, &stderr) != 1 || strings.Contains(out.String()+stderr.String(), "private") {
		t.Fatal(out.String(), stderr.String())
	}
	checkHelpSchema(t, doc.Forms[0].Result, out.String(), true)
	checkHelpSchema(t, doc.ErrorSchema, stderr.String(), true)
	var got batchCheckResult
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Compatible != 1 || got.Incompatible != 3 || got.Unknown != 1 || len(got.Targets) != 5 ||
		len(got.Targets[1].Reasons) != 1 || len(got.Targets[2].Reasons) != 1 || len(got.Targets[3].Reasons) != 2 || len(got.Targets[4].Reasons) != 1 ||
		got.Targets[0].Status != "compatible" || got.Targets[1].Reasons[0] != (batchCheckReason{Code: "missing_column", Schema: "main", Table: "Sales", Column: "Email"}) ||
		got.Targets[2].Reasons[0].Code != "missing_table" || got.Targets[3].Reasons[0].Code != "type_mismatch" ||
		got.Targets[3].Reasons[1].Code != "missing_column" || got.Targets[4].Reasons[0].ErrorCode != errcode.InvalidProfile {
		t.Fatal(out.String(), err)
	}
	out.Reset()
	stderr.Reset()
	if Run(t.Context(), "test", append(args, "--format", "table"), nil, &out, &stderr) != 1 ||
		!strings.Contains(out.String(), "south / south-dev · incompatible\n  missing_column · main · Sales · Email") ||
		!strings.Contains(out.String(), "offline · unknown") || strings.Contains(out.String()+stderr.String(), "private") {
		t.Fatal(out.String(), stderr.String())
	}
}

func TestBatchDeliverCLI(t *testing.T) {
	reportMaskProfiles(t)
	saveReportSQL(t, "orders", "SELECT id, {{note:text}} AS email FROM orders")
	args := []string{"batch", "deliver", "orders", "--clients", "acme,beta", "--param", "note=private_value",
		"--output-dir", testutil.RealTempDir(t), "--output-format", "csv"}
	var out, stderr bytes.Buffer
	code := Run(t.Context(), "test", append(args, "--json"), nil, &out, &stderr)
	if code != 1 || strings.Contains(out.String()+stderr.String(), "private_value") {
		t.Fatalf("unexpected partial delivery %d: %s %s", code, out.String(), stderr.String())
	}
	doc := readCommandHelp(t, "batch deliver")
	checkHelpSchema(t, doc.Forms[0].Result, out.String(), true)
	checkHelpSchema(t, doc.ErrorSchema, stderr.String(), true)
	got := batchReceipt(t, out.String())
	if got.Succeeded != 1 || got.Failed != 1 || !got.Deliver || !got.RequireComplete ||
		got.Targets[0].Delivery == nil || !got.Targets[0].Delivery.Verified || got.Targets[0].ReceiptPath == "" ||
		got.Targets[1].ErrorCode != "invalid_input" || got.Targets[1].batchOutput != (batchOutput{}) {
		t.Fatal(out.String())
	}
	if entries, err := os.ReadDir(filepath.Dir(got.Manifest)); err != nil || len(entries) != 2 {
		t.Fatal("missing profile mask left delivery files", entries, err)
	}
	human, _ := run(t, "", 0, append(args, "--format=table", "--dry-run")...)
	if !strings.Contains(human, "one verified ZIP per target") || !strings.Contains(human, "complete results required") {
		t.Fatal(human)
	}
}

// A completed integrity check has a result even when the delivery fails.
func TestReportVerifyCLI(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(testutil.RealTempDir(t))
	run(t, "SELECT id, customer_id FROM orders", 0, "--demo", "report", "--csv", "orders.csv", "--mask", "customer_id",
		"--manifest", "delivery.json", "--limit", "2", "--json")
	doc := readCommandHelp(t, "report verify")
	var out, stderr bytes.Buffer
	code := Run(t.Context(), "test", []string{"report", "verify", "delivery.json", "--require-mask", "1", "--json"}, nil, &out, &stderr)
	if code != 1 || strings.Contains(out.String()+stderr.String(), "customer_id") {
		t.Fatalf("unexpected result %d: %s %s", code, out.String(), stderr.String())
	}
	checkHelpSchema(t, doc.Forms[0].Result, out.String(), true)
	checkHelpSchema(t, doc.Forms[0].Result, strings.Replace(out.String(), `"status":"match"`, `"status":"unknown"`, 1), false)
	checkHelpSchema(t, doc.ErrorSchema, stderr.String(), true)
	var v export.Verification
	checkCLIRecovery(t, stderr.String(), "inspect_verification")
	if err := json.Unmarshal(out.Bytes(), &v); err != nil || v.OK || !v.Observed.OK || v.Declared.Completeness != "incomplete" ||
		v.Declared.RowCount != 2 || !slices.Equal(v.Declared.MaskedColumns, []int{1}) || len(v.MissingMasks) != 0 {
		t.Fatal(out.String(), err)
	}
}

func TestReportDeliverCLI(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(testutil.RealTempDir(t))
	saveReportSQL(t, "orders", "SELECT id FROM orders ORDER BY id")
	args := []string{"--demo", "report", "deliver", "orders", "--output-format", "csv", "--zip", "orders.zip"}
	doc := readCommandHelp(t, "report deliver")
	_, reviewErr := run(t, "publish\n", 2, append(args, "--review", "--json")...)
	checkHelpSchema(t, doc.ErrorSchema, reviewErr, true)
	checkErrorCode(t, reviewErr, "invalid_input", "correct_input")
	out, _ := run(t, "", 0, append(args, "--format=json")...)
	checkHelpSchema(t, doc.Forms[0].Result, out, true)
	var receipt export.DeliveryReceipt
	if json.Unmarshal([]byte(out), &receipt) != nil || !receipt.Verified || receipt.ZIP != "orders.zip" ||
		receipt.RowCount != 7 || receipt.Truncated || receipt.Metadata.Limit != 0 || receipt.Comparison != nil {
		t.Fatal(out)
	}
	_, msg := run(t, "", 1, append(args, "--json")...)
	checkHelpSchema(t, doc.ErrorSchema, msg, true)
	checkErrorCode(t, msg, "export_conflict", "choose_new_file")
	human, _ := run(t, "", 0, append(args[:len(args)-1], "human.zip", "--format=table")...)
	if !strings.Contains(human, "Verified local ZIP human.zip") || !strings.Contains(human, "7 rows per file") {
		t.Fatal(human)
	}
}

func TestReportPackageCLI(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(testutil.RealTempDir(t))
	prepareHelpExample(t, "report package")
	doc := readCommandHelp(t, "report package")
	form := doc.Forms[0]
	if !form.Flags["file"].Required || !form.Flags["zip"].Required || !form.Flags["param"].Repeatable ||
		form.Flags["dry-run"] == nil || form.Flags["report-theme"] == nil || len(form.ExactlyOne) != 4 || form.Flags["output-format"] != nil {
		t.Fatal("wrong package flags")
	}
	args := []string{"report", "package", "-f", "package.json", "--param=minimum=0", "--zip=overview.zip"}
	for _, flags := range [][]string{
		nil, {"--demo=false"}, {"--conn=reader", "--demo"}, {"--demo", "--demo"},
		{"--demo", "--dry-run", "--html=other.html"}, {"--demo", "--output-format=csv"},
		{"--demo", "--param=minimum=1"}, {"--demo", "--timeout=0s"}, {"--demo", "--mask=email"},
		{"--demo", "--zip=second.zip"}, {"--demo", "--format=csv"},
	} {
		_, message := run(t, "", 2, slices.Concat(args, []string{"--json"}, flags)...)
		checkHelpSchema(t, doc.ErrorSchema, message, true)
	}
	out, _ := run(t, "", 0, append(args, "--conn=unknown", "--dry-run")...)
	checkHelpSchema(t, form.Result, out, true)
	if !strings.Contains(out, "required_profile_masks") || strings.Contains(out, "unknown") {
		t.Fatal(out)
	}
	human, _ := run(t, "", 0, append(args, "--demo", "--format=table")...)
	for _, want := range []string{"Verified local ZIP overview.zip", "section-01.csv", "section-02.csv", "7 rows", "Review overview.html", "separate read-only queries"} {
		if !strings.Contains(human, want) {
			t.Fatal(human)
		}
	}
	_, message := run(t, "", 1, append(args, "--demo")...)
	checkErrorCode(t, message, "export_conflict", "choose_new_file")
}

func TestReportCompareCLI(t *testing.T) {
	reportMaskProfiles(t)
	saveReportSQL(t, "orders", `WITH sales(month, sku, variant, amount, qty) AS (VALUES
		('2026-01','private-a',1,'0.10',0), ('2026-01','private-a',2,'0.20',0), ('2026-01','private-b',1,'1.70',0),
		('2026-02','private-a',1,'0.30',4), ('2026-02','private-a',2,'0.20',0), ('2026-02','private-c',1,'1.00',2))
		SELECT sku, variant, amount, qty, CASE WHEN {{m:month}}='2026-01' THEN 'private-email' END AS email,
			{{customer:text}} AS tag, month AS private_unselected
		FROM sales WHERE month={{m:month}} AND {{customer:text}}='private=customer' ORDER BY sku, variant`)
	args := []string{"--conn", "acme/prod", "report", "compare", "orders", "--period=m", "--before=2026-01", "--after=2026-02",
		"--param=customer=private=customer", "--key=sku", "--key=variant", "--value=amount", "--value=qty", "--mask= Tag "}
	out, _ := run(t, "ignored", 0, args...)
	var got reportCompareResult
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Report != "orders" || got.Connection != "reader" || got.Driver != "sqlite" ||
		got.Limit != defaultLimit || got.MaxBytes != export.DisplayMaxBytes || got.Period != "m" || !slices.Equal(got.Key, []string{"sku", "variant"}) ||
		!slices.Equal(got.MaskedColumns, []int{4, 5}) || !slices.Equal(got.ProfileMaskedColumns, []int{4}) ||
		got.BeforeRowCount != 3 || got.AfterRowCount != 3 || got.Truncated || got.AddedCount != 1 || got.RemovedCount != 1 ||
		got.ChangedCount != 1 || got.UnchangedCount != 1 || len(got.Totals) != 2 {
		t.Fatal(err, out)
	}
	amount, qty := got.Totals[0], got.Totals[1]
	if amount.Column != "amount" || *amount.Before != "2" || *amount.After != "1.5" || *amount.Difference != "-0.5" ||
		*amount.AbsoluteDifference != "0.5" || *amount.PercentageChange != "-25" || amount.UndefinedReason != "" ||
		qty.Column != "qty" || *qty.Before != "0" || *qty.After != "6" || *qty.Difference != "6" ||
		qty.PercentageChange != nil || qty.UndefinedReason != "zero_baseline" {
		t.Fatal(out)
	}
	doc := readCommandHelp(t, "report compare")
	checkHelpSchema(t, doc.Forms[0].Result, out, true)
	human, _ := run(t, "", 0, append(args, "--format=table")...)
	for _, want := range []string{"Independent reads", "1 added · 1 removed · 1 changed · 1 unchanged", "[4 5] · required by profile [4]", "-0.5", "-25", "zero baseline"} {
		if !strings.Contains(human, want) {
			t.Fatal(human)
		}
	}
	_, msg := run(t, "", 2, append(args, "--mask=SKU", "--json")...)
	checkHelpSchema(t, doc.ErrorSchema, msg, true)
	if !strings.Contains(msg, "--key column 1 is masked") {
		t.Fatal(msg)
	}
	for _, forbidden := range []string{"private", "2026-0", "SELECT", "MASK_TEST_URL", "email", `"rows"`} {
		if strings.Contains(out+human+msg, forbidden) {
			t.Fatalf("unexpected %q in comparison output", forbidden)
		}
	}
}

func isolatedHelpCLI(t *testing.T) {
	t.Helper()
	isolatedCLI(t)
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("private invalid config"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAZYDB_AUDIT_DIR", path) // An audit attempt would write a warning.
}

func TestBriefHelpCLI(t *testing.T) {
	isolatedHelpCLI(t)
	t.Setenv("LAZYDB_DSN", "private-invalid-dsn")
	var out, stderr bytes.Buffer
	args := []string{"help", "--brief", "--json"}
	if code := Run(t.Context(), "test", args, nil, &out, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("brief help without stdin: %d, %s", code, stderr.String())
	}
	again, _ := run(t, "unread input", 0, "--format=json", "help", "--brief")
	if out.String() != again || strings.Contains(again, "private-invalid-dsn") {
		t.Fatal("expected stable offline command discovery")
	}
	full, _ := run(t, "", 0, "--help", "--json")
	t.Logf("brief guide: %d bytes, full guide: %d bytes", out.Len(), len(full))
	if out.Len() >= 8*1024 || out.Len() >= len(full) || strings.Contains(full, `"brief"`) {
		t.Fatal("oversized index or brief flag exposed in the global guide")
	}

	s := readCommandHelp(t, "query").ErrorSchema
	for _, args := range [][]string{
		{"help", "--brief"}, {"help", "--brief", "--format=table"}, {"help", "--brief", "--json=false"},
		{"help", "--brief=false", "--json"}, {"help", "--brief", "--brief", "--json"},
		{"help", "--brief", "--json", "--json"}, {"help", "--brief", "--json", "--format=csv"},
		{"help", "--brief", "--json", "--dsn=private"}, {"help", "--brief", "--json", "--limit=private"},
		{"--brief=private", "help", "--json"}, {"--private=value", "help", "--brief", "--json"},
		{"help", "query", "--brief", "--json"}, {"help", "report", "preview", "--brief", "--json"},
		{"--brief", "--json"}, {"--help", "--brief", "--json"}, {"--version", "--brief", "--json"},
		{"query", "--brief", "--json"}, {"setup", "--brief", "--json"}, {"update", "--brief", "--json"},
	} {
		_, msg := run(t, "", 2, args...)
		if strings.Contains(msg, "private") || !strings.Contains(msg, `"code":"invalid_input"`) {
			t.Fatalf("%v: %s", args, msg)
		}
		checkHelpSchema(t, s, msg, true)
	}
}

func TestTaskHelpCLI(t *testing.T) {
	isolatedHelpCLI(t)
	t.Setenv("LAZYDB_DSN", "private-invalid-dsn")
	var out, stderr bytes.Buffer
	args := []string{"help", "task", "delivery", "--json", "--limit", "1"}
	if code := Run(t.Context(), "test", args, nil, &out, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("task help without stdin: %d, %s", code, stderr.String())
	}
	again, _ := run(t, "private input", 0, "--format=json", "help", "--limit=1", "task", "delivery")
	if out.String() != again || strings.Contains(again, "private") {
		t.Fatal("expected stable offline task help")
	}
	var result taskResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || len(result.Commands) != 1 ||
		result.Commands[0].Name != "report deliver" || !result.Truncated || result.Omitted != 4 {
		t.Fatalf("unexpected limited result: %v, %s", err, again)
	}

	s := readCommandHelp(t, "query").ErrorSchema
	for _, args := range [][]string{
		{"help", "task"}, {"help", "task", "--limit", "1", "--json"},
		{"help", "task", "", "--json"}, {"help", "task", "private", "--json"},
		{"help", "task", "re", "--json"}, {"help", "task", "review", "render", "--json"},
		{"help", "task", "preview", "--format=table"}, {"help", "task", "render", "--json=false"},
		{"help", "task", "render", "--json", "--format=json"}, {"help", "task", "render", "--json", "--json"},
		{"help", "task", "render", "--json", "--limit=0"}, {"help", "task", "review", "--limit=11", "--json"},
		{"help", "task", "verify", "--limit=1", "--limit=2", "--json"},
		{"help", "task", "verify", "--limit=private", "--json"}, {"--private=value", "help", "task", "--json"},
		{"help", "task", "delivery", "--dsn=private", "--json"}, {"help", "task", "delivery", "--zip=private", "--json"},
		{"help", "task", "review", "--file=-", "--json"}, {"help", "task", "query", "--demo", "--json"},
		{"help", "task", "discovery", "--brief", "--json"}, {"help", "task", "preview", "--task=private", "--json"},
	} {
		_, msg := run(t, "private input", 2, args...)
		if strings.Contains(msg, "private") || !strings.Contains(msg, `"code":"invalid_input"`) {
			t.Fatalf("%v: %s", args, msg)
		}
		checkHelpSchema(t, s, msg, true)
	}
}

func TestCapabilitiesCLI(t *testing.T) {
	isolatedHelpCLI(t)
	t.Setenv("LAZYDB_DSN", "private_value")
	doc := readCommandHelp(t, "capabilities")
	form := doc.Forms[0]
	if !slices.Equal(form.Outputs, []string{"json"}) || !slices.Equal(form.Flags["format"].Enum, form.Outputs) ||
		len(form.AtMostOne) != 5 || form.Flags["dsn"] != nil || form.Flags["require-approval"] == nil {
		t.Fatal("inaccurate capabilities help")
	}
	out, _ := run(t, "", 0, "capabilities", "--json")
	again, _ := run(t, "unread", 0, "--format=json", "capabilities")
	checkHelpSchema(t, form.Result, out, true)
	if out != again || len(out) > 2048 || strings.Contains(out, "private_value") {
		t.Fatal("expected compact and stable offline discovery")
	}
	for _, flags := range [][]string{
		{"private_value"}, {"--dsn", "private_value"}, {"--sqlite", "private_value"}, {"--file", "private_value"},
		{"--demo=false"}, {"--conn="}, {"--policy", "-"}, {"--discovery", "-"}, {"--grant="}, {"--require-approval", "private_value"},
		{"--conn", "private_value", "--demo"}, {"--policy", "private_value", "--discovery", "private_value"},
		{"--grant", "private_value", "--policy", "private_value"}, {"--conn", "private_value", "--grant", "private_value"},
		{"--policy", "private_value", "--policy", "private_value"}, {"--timeout", "0s"}, {"--limit", "1"},
		{"--json=false"}, {"--json", "--json"}, {"--format", "table"}, {"--demo=private_value"}, {"--private_value"},
	} {
		_, msg := run(t, "", 2, append([]string{"capabilities"}, flags...)...)
		if strings.Contains(msg, "private_value") || !strings.Contains(msg, `"code":"invalid_input"`) {
			t.Fatal(msg)
		}
		checkHelpSchema(t, doc.ErrorSchema, msg, true)
	}
}

func TestScopedHelpCLI(t *testing.T) {
	isolatedHelpCLI(t)
	global, _ := run(t, "", 0, "--help", "--json")
	for _, args := range [][]string{{"help", "--json"}, {"diff", "--help", "--json"}, {"report", "preview", "-h", "--json"}} {
		if out, _ := run(t, "", 0, args...); out != global {
			t.Fatalf("%v changed the global guide", args)
		}
	}
	out, _ := run(t, "private input", 0, "help", "report", "preview", "--json")
	again, _ := run(t, "", 0, "--format=json", "help", "report", "preview")
	if out != again || strings.Contains(out, "private") || strings.Contains(out, `"commands"`) || len(out) >= len(global) {
		t.Fatal("expected a stable offline guide limited to report preview")
	}
	doc := readCommandHelp(t, "query")
	for _, args := range [][]string{
		{"help", "private", "--json"}, {"--json", "help", "report", "private"},
		{"help", "report", "run", "private", "--json"}, {"help", "report run", "--json"},
		{"help", "query", "", "--json"}, {"help", "diff", "--private=value", "--json"},
		{"help", "query", "--dsn=private", "--json"}, {"help", "report", "--limit=private", "--json"},
		{"help", "query", "--format=csv", "--json"}, {"help", "query", "--json", "--json"},
	} {
		_, msg := run(t, "", 2, args...)
		if strings.Contains(msg, "private") || !strings.Contains(msg, `"code":"invalid_input"`) {
			t.Fatal(msg)
		}
		checkHelpSchema(t, doc.ErrorSchema, msg, true)
	}
}

func TestUpdateFromSource(t *testing.T) {
	isolatedCLI(t)
	for _, args := range [][]string{{"update", "--json"}, {"update", "--apply", "--json"}} {
		var out, stderr bytes.Buffer
		code := Run(t.Context(), "v1.0.0", args, nil, &out, &stderr)
		if code != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), "package manager") {
			t.Fatalf("source build allowed update: %d %s %s", code, out.String(), stderr.String())
		}
		checkHelpSchema(t, readCommandHelp(t, "update").ErrorSchema, stderr.String(), true)
	}
}

func TestConnectionNamesOnly(t *testing.T) {
	for _, env := range []string{"XDG_CONFIG_HOME", "APPDATA", "HOME"} {
		t.Setenv(env, t.TempDir())
	}
	cfg := &config.Config{}
	cfg.AddConnection(config.Connection{Name: "local", Host: "private", Password: "secret"})
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, "", 0, "connections")
	if out != "{\"connections\":[\"local\"]}\n" {
		t.Fatal(out)
	}
	_, msg := run(t, "", 2, "tables", "--conn", "missing")
	if !json.Valid([]byte(msg)) || strings.Contains(msg, "secret") {
		t.Fatal(msg)
	}
}

func TestConnectionsImportCLI(t *testing.T) {
	isolatedKeyringCLI(t)
	t.Chdir(t.TempDir())
	// No matching keyring entry, valid database URL or SQLite database
	// exists. Validation only needs the profile shapes and file metadata.
	t.Setenv("PRIVATE_POSTGRES_URL", "postgres://user:never_print@invalid:bad/db")
	t.Setenv("PRIVATE_MYSQL_URL", "mysql://user:never_print@invalid:bad/db")
	t.Setenv("PRIVATE_ORACLE_URL", "")
	cfg := &config.Config{
		Connections: []config.Connection{{Name: "locked", Keyring: "dsn-0123456789abcdef0123456789abcdef"}},
		Clients:     []config.Client{{Name: "North", Profiles: []string{"locked"}}},
		History:     true,
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	before := readProfileConfig(t)
	const manifest = `{"version":1,"profiles":[
		{"name":"orders","env":"PRIVATE_POSTGRES_URL","production":true,"client":"North"},
		{"name":"analytics","env":"PRIVATE_MYSQL_URL","client":"North"},
		{"name":"archive","env":"PRIVATE_ORACLE_URL"},
		{"name":"São Paulo","sqlite":"private fixture.db","production":false}
	]}`
	for name, data := range map[string]string{"private fixture.db": "synthetic fixture", "profiles.json": manifest} {
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	doc := readCommandHelp(t, "connections import")
	form := doc.Forms[0]
	if !form.Flags["file"].Required || !slices.Equal(form.ExactlyOne, []string{"dry-run", "apply"}) || form.Flags["dsn"] != nil {
		t.Fatal("incorrect import flags")
	}
	plan, _ := run(t, "", 0, "connections", "import", "--file", "profiles.json", "--dry-run", "--json")
	const want = `{"dry_run":true,"count":4,"production_count":1,"assigned_count":2,"profiles":[{"name":"orders","source":"env","production":true,"client":"North"},{"name":"analytics","source":"env","production":false,"client":"North"},{"name":"archive","source":"env","production":false},{"name":"São Paulo","source":"sqlite","production":false}]}`
	if strings.TrimSpace(plan) != want {
		t.Fatal("unexpected plan", plan)
	}
	checkHelpSchema(t, form.Result, plan, true)
	table, _ := run(t, manifest, 0, "--dry-run", "connections", "import", "-f", "-", "--format=table")
	if !strings.Contains(table, "Dry run") || !strings.Contains(table, "São Paulo") || strings.Contains(strings.ToLower(table), "private") || readProfileConfig(t) != before {
		t.Fatal("dry run changed settings or exposed inputs", table)
	}
	receipt, _ := run(t, manifest, 0, "connections", "import", "--file=-", "--apply", "--json")
	checkHelpSchema(t, form.Result, receipt, true)
	if receipt != strings.Replace(plan, `"dry_run":true`, `"dry_run":false`, 1) {
		t.Fatal("receipt differs from plan", receipt)
	}
	abs, err := filepath.Abs("private fixture.db")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Connections = append(cfg.Connections,
		config.Connection{Name: "orders", Env: "PRIVATE_POSTGRES_URL", Production: true},
		config.Connection{Name: "analytics", Env: "PRIVATE_MYSQL_URL"},
		config.Connection{Name: "archive", Env: "PRIVATE_ORACLE_URL"},
		config.Connection{Name: "São Paulo", Driver: "sqlite", Database: abs},
	)
	cfg.Clients[0].Profiles = append(cfg.Clients[0].Profiles, "orders", "analytics")
	if got, err := config.Load(); err != nil || !reflect.DeepEqual(got, cfg) || strings.Contains(readProfileConfig(t), "never_print") {
		t.Fatal("unexpected configuration after import", err)
	}
	after := readProfileConfig(t)
	for _, mode := range []string{"--apply", "--dry-run"} {
		_, msg := run(t, "", 2, "connections", "import", "-f", "profiles.json", mode, "--json")
		checkHelpSchema(t, doc.ErrorSchema, msg, true)
		if !strings.Contains(msg, "profiles[0]") || strings.Contains(msg, "orders") || readProfileConfig(t) != after {
			t.Fatal("repeat import changed settings or exposed values", msg)
		}
	}
}

func TestConnectionsImportSecretRefCLI(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("PATH", t.TempDir())
	const ref = "op://private/item/database_url"
	const manifest = `{"version":1,"profiles":[
		{"name":"dev","env":"DEV_URL"},
		{"name":"prod","secret_ref":"` + ref + `","production":true}
	]}`
	add := readCommandHelp(t, "connections add").Forms[0]
	for _, mode := range []string{"--dry-run", "--apply"} {
		args := []string{"connections", "import", "-f", "-", mode, "--json"}
		if add.Flags["secret-ref"] == nil {
			_, msg := run(t, manifest, 2, args...)
			if !strings.Contains(msg, "profiles[1]") || strings.Contains(msg, "private") {
				t.Fatal("unsupported secret reference did not fail safely")
			}
			continue
		}
		out, _ := run(t, manifest, 0, args...)
		if strings.Contains(out, "private") || !strings.Contains(out, `"name":"prod","source":"secret_ref","production":true`) {
			t.Fatal("expected only the public source type")
		}
		if mode == "--apply" && !strings.Contains(readProfileConfig(t), ref) {
			t.Fatal("reference was not preserved")
		}
	}
}

func TestConnectionsImportFailureCLI(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	const valid = `{"version":1,"profiles":[{"name":"dev","env":"PRIVATE_URL"}]}`
	if err := os.WriteFile("--dry-run", []byte(valid), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"-f", "-"}, {"--apply"}, {"--dry-run"}, {"-f", "-", "--yes"},
		{"-f", "-", "--apply", "--dry-run"}, {"-f", "-", "--apply=false"},
		{"-f", "-", "--apply", "--dry-run=false"}, {"-f", "-", "--dry-run", "--apply=false"},
		{"-f", "-", "--apply", "--apply"}, {"-f", "-", "--file", "-", "--apply"},
		{"-f", "-", "--apply", "--conn", "private"}, {"-f", "-", "--apply", "--keyring"},
		{"-f", "-", "--apply", "--demo=false"}, {"-f", "-", "--apply", "--timeout", "1s"},
		{"-f", "-", "--apply", "--format=csv"}, {"-f", "-", "--apply", "--format=table"},
		{"-f", "-", "--apply", "private"}, {"--apply=private"}, {"--private=value"},
		{"--file", "--dry-run", "--apply"}, {"--file", "private", "--apply"}, {"-f", ".", "--dry-run"},
	} {
		_, msg := run(t, valid, 2, append(append([]string{"connections", "import"}, args...), "--json")...)
		if strings.Contains(msg, "private") || !json.Valid([]byte(msg)) {
			t.Fatalf("failed to redact %v: %s", args, msg)
		}
	}
	for _, flag := range []string{"--apply", "--apply=false"} {
		_, msg := run(t, valid, 2, flag, "--json")
		if !strings.Contains(msg, `"code":"invalid_input"`) {
			t.Fatal("unscoped apply must be a usage error")
		}
	}
	run(t, "", 2, "connections", "list", "--apply")
	run(t, "", 2, "report", "--apply", "--dry-run", "--csv", "x.csv", "SELECT 1")
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("invalid flags created a configuration directory")
	}
	run(t, valid, 0, "connections", "import", "-f", "-", "--apply")
	if cfg, err := config.Load(); err != nil || cfg.ActiveConnIndex != -1 {
		t.Fatal("first import selected a target", err)
	}
	before := readProfileConfig(t)
	const prefix = `{"version":1,"profiles":[{"name":"new","env":"NEW_URL"},`
	for _, bad := range []string{
		prefix + `{"name":"broken","password":"private"}]}`,
		prefix + `{"name":"broken","secret_ref":"op://private/db/url?invalid"}]}`,
		prefix + `{"name":"broken","env":"URL","client":"private"}]}`,
		prefix + `{"name":"broken","sqlite":"private.db"}]}`,
		prefix + `{"name":"broken","env":"postgres://private@host/db"}]}`,
		prefix + `{"name":"dev","env":"URL"}]}`,
		valid + strings.Repeat(" ", config.MaxImportBytes),
	} {
		_, msg := run(t, bad, 2, "connections", "import", "-f", "-", "--apply", "--json")
		if strings.Contains(msg, "private") || !json.Valid([]byte(msg)) || readProfileConfig(t) != before {
			t.Fatal("invalid batch modified configuration or leaked input", msg)
		}
	}
}

func TestConnectionsImportUnsafeConfigCLI(t *testing.T) {
	isolatedCLI(t)
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const valid = `{"version":1,"profiles":[{"name":"new","env":"URL"}]}`
	for _, tc := range []struct {
		raw  string
		code int
	}{
		{`null`, 1}, {`{"connections":private}`, 1},
		{`{"private":1}`, 1}, {`{"connections":[],"Connections":[]}`, 1},
		{`{"connections":[{"name":"old","env":"X","private":true}]}`, 1},
		{`{"active_conn_index":12}`, 2}, {`{"appearance_profile":"private"}`, 2},
		{`{"clients":[{"name":"A","profiles":["old"]},{"name":"B","profiles":["old"]}]}`, 2},
		{`{"connections":[{"name":"old","env":"X"},{"name":"old","env":"Y"}]}`, 2},
		{`{"connections":[{"name":"old","keyring":"private"}]}`, 2},
		{`{"clients":[{"name":"A","profiles":["new"]}]}`, 2},
	} {
		if err := os.WriteFile(path, []byte(tc.raw), 0600); err != nil {
			t.Fatal(err)
		}
		_, msg := run(t, valid, tc.code, "connections", "import", "-f", "-", "--apply", "--json")
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") || readProfileConfig(t) != tc.raw {
			t.Fatal("unsafe configuration was overwritten or exposed", msg)
		}
	}
}

func TestConnectionsImportCommitCLI(t *testing.T) {
	isolatedCLI(t)
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "profiles.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	if err := os.WriteFile("archive.db", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(&config.Config{History: true, ActiveConnIndex: -1}); err != nil {
		t.Fatal(err)
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	before := readProfileConfig(t)
	args := []string{"connections", "import", "-f", "-", "--apply", "--json"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out, stderr bytes.Buffer
	code := Run(ctx, "test", args, bytes.NewReader(raw), &out, &stderr)
	if code != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), "cancelled") || readProfileConfig(t) != before {
		t.Fatal("cancelled apply changed configuration or wrote a receipt", stderr.String())
	}

	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		dir := filepath.Dir(path)
		if err := os.Chmod(dir, 0500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(dir, 0700)
		run(t, string(raw), 0, "connections", "import", "-f", "-", "--dry-run", "--json")
		_, msg := run(t, string(raw), 1, args...)
		if !strings.Contains(msg, "permission_denied") || strings.Contains(msg, dir) || readProfileConfig(t) != before {
			t.Fatal("failed save changed configuration or exposed paths", msg)
		}
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}

	// A closed output stream after the atomic save must not suggest retrying
	// a batch that has already been committed.
	closed, err := os.CreateTemp(t.TempDir(), "private")
	if err != nil {
		t.Fatal(err)
	}
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	code = Run(t.Context(), "test", args, bytes.NewReader(raw), closed, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "profiles saved") || strings.Contains(stderr.String(), "private") {
		t.Fatal("ambiguous save result", stderr.String())
	}
	if got, err := config.Load(); err != nil || len(got.Connections) != 3 || !got.History || got.ActiveConnIndex != -1 {
		t.Fatal("missing committed example profiles or lost preferences", err)
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("expected a private configuration file", err)
	}
}

func TestConnectionsImportOPPrivateInput(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("PATH", t.TempDir())
	for _, format := range []string{"table", "json"} {
		raw := strings.Replace(opSelectionFixture, "f2", "postgres://do_not_emit@host/db", 1)
		_, msg := run(t, raw, 2, "connections", "import-op", "-f", "-", "--dry-run", "--format", format)
		if !strings.Contains(msg, "profiles[1]") || strings.Contains(msg, "do_not_emit") {
			t.Fatal("selection error must identify the row without printing input")
		}
	}
}

func TestConnectionsImportOPClientErrors(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("PATH", t.TempDir())
	for _, format := range []string{"json", "table"} {
		for _, change := range [][2]string{
			{"private_email", "do_not_emit,private"},
			{`"alias":"prod"`, `"alias":"do_not_emit/path"`},
			{`"f2"`, `"postgres://do_not_emit@host/db"`},
		} {
			raw := strings.Replace(opOnboarding, change[0], change[1], 1)
			_, msg := run(t, raw, 2, "connections", "import-op", "-f", "-", "--dry-run", "--format", format)
			if !strings.Contains(msg, "profiles[1]") || strings.Contains(msg, "do_not_emit") || strings.Contains(msg, "op://") {
				t.Fatal("unsafe or imprecise onboarding error")
			}
		}
	}
}

func TestSchemaDiffTargets(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	t.Setenv("TEST_PRIVATE_URL", "postgres://user:never_print@host:bad/db")
	missing := filepath.Join(t.TempDir(), "never_print.db")
	cfg := &config.Config{Connections: []config.Connection{
		{Name: "bad", Env: "TEST_PRIVATE_URL"},
		{Name: "gone", Driver: "sqlite", Database: missing},
		{Name: "duplicate", Env: "TEST_PRIVATE_URL"}, {Name: "duplicate", Env: "TEST_PRIVATE_URL"},
	}}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"diff", "--from", "a"}, {"diff", "--to", "b"}, {"diff", "--from=", "--to", "b"},
		{"diff", "--from", "bad", "--to", "missing"}, {"diff", "--from", "duplicate", "--to", "bad"},
		{"diff", "--from", "postgres://user:never_print@db/", "--to", "bad"},
		{"query", "--from", "a", "--to", "b"}, {"diff", "--from", "bad", "--to", "bad", "--from", "a"},
		{"diff", "a", "b", "--key", "id", "--from", "bad", "--to", "bad"},
	} {
		_, msg := run(t, "", 2, args...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "never_print") {
			t.Fatal(msg)
		}
	}
	for _, flag := range []string{"--conn=a", "--dsn=never_print", "--sqlite=a", "--demo", "--key=id", "--file=x",
		"--format=csv", "--limit=1", "--input=json", "--interactive", "--timeout=0s", "--yes", "--mask=a"} {
		run(t, "", 2, "diff", "--from", "bad", "--to", "bad", flag)
	}
	for _, name := range []string{"bad", "gone"} {
		_, msg := run(t, "", 1, "diff", "--from", name, "--to", "bad")
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "never_print") || !strings.Contains(msg, "--from") {
			t.Fatal(msg)
		}
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("created missing SQLite target")
	}
}

func TestQueryDiffUsage(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	t.Setenv("DIFF_FIXTURE", db.DemoDSN)
	cfg := &config.Config{Connections: []config.Connection{
		{Name: "a", Env: "DIFF_FIXTURE"}, {Name: "b", Env: "DIFF_FIXTURE"},
		{Name: "ambiguous", Env: "DIFF_FIXTURE"}, {Name: "ambiguous", Env: "DIFF_FIXTURE"},
	}}
	cfg.Clients = []config.Client{{Name: "private", Profiles: []string{"a"}, Aliases: config.ClientAliases{"alias": "a"}}}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	const query = "SELECT 1 AS id"
	for _, flags := range [][]string{
		{"--key=id"}, {"--from=a", "--key=id"}, {"--to=b", "--key=id"}, {"--from=a", "--to=b"},
		{"--from=a", "--to=a", "--key=id"}, {"--from=a", "--to=ambiguous", "--key=id"},
		{"--from=A", "--to=b", "--key=id"}, {"--from=private/alias", "--to=b", "--key=id"},
		{"--from=postgres://private@db/", "--to=b", "--key=id"},
	} {
		_, msg := run(t, query, 2, append([]string{"diff", "query"}, flags...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	args := []string{"diff", "query", "--from=a", "--to=b", "--key=id", "--json"}
	for _, extra := range []string{"--conn=a", "--demo", "--sqlite=private", "--dsn=private", "--from=a", "--to=b",
		"--input=csv", "--interactive", "--format=csv", "--limit=0", "--limit=501", "--limit=private", "--timeout=0s",
		"--key=id", "--key=", "--key= ", "--key=ID", "--mask=,", "--file=", "--file=private", "SELECT 'private'"} {
		_, msg := run(t, query, 2, append(args, extra)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	for _, sql := range []string{"", "SELECT 1; SELECT 'private'", "DELETE FROM private",
		"WITH x AS (DELETE FROM private RETURNING id) SELECT id FROM x", "SELECT id INTO private FROM orders",
		"SELECT 1 AS id -- " + strings.Repeat("a", snapshotSQLBytes)} {
		_, msg := run(t, sql, 2, args...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
}

func TestSSHProfiles(t *testing.T) {
	isolatedKeyringCLI(t)
	t.Setenv("SSH_AUTH_SOCK", "")
	const dsn = "postgres://user:do_not_emit@database.invalid/dev?sslmode=verify-full"
	t.Setenv("DB_URL", dsn)
	path := filepath.Join(t.TempDir(), "known_hosts")
	// Both provisioning paths work offline, even before known_hosts exists.
	for _, source := range []string{"env", "keyring"} {
		args := []string{"connections", "add", source, "--production", "--ssh", "reader@jump.invalid:2222", "--ssh-known-hosts", path, "--json"}
		if source == "env" {
			args = append(args, "--env", "DB_URL")
		} else {
			args = append(args, "--keyring")
		}
		out, _ := run(t, dsn, 0, args...)
		if strings.Contains(out, "jump.invalid") || strings.Contains(readProfileConfig(t), "do_not_emit") {
			t.Fatal("profile exposed configuration or credentials")
		}
		cfg, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		p := cfg.ActiveConnection()
		if p == nil || p.SSH == nil || !p.Production || p.SSH.User != "reader" || p.SSH.Address() != "jump.invalid:2222" || p.SSH.KnownHosts != path {
			t.Fatal("missing SSH profile settings")
		}
		if got, err := p.ResolveDSN(); err != nil || got != dsn {
			t.Fatal("SSH changed database credentials or TLS settings")
		}
		_, msg := run(t, "", 1, "ping", "--conn", source, "--json")
		if !strings.Contains(msg, "known_hosts") || strings.Contains(msg, path) || strings.Contains(msg, "do_not_emit") {
			t.Fatal("expected safe SSH setup diagnostic")
		}
	}
	out, _ := run(t, "", 0, "connections", "--json")
	if strings.TrimSpace(out) != `{"connections":["env","keyring"]}` {
		t.Fatal("expected names only")
	}
	run(t, "", 0, "config", "check", "--json")
	t.Setenv("DB_URL", db.DemoDSN)
	run(t, "", 1, "--conn", "env", "ping")
	run(t, "", 0, "--demo", "ping")
}

func TestSSHProfileValidation(t *testing.T) {
	isolatedKeyringCLI(t)
	for _, flags := range [][]string{
		{"--ssh", ""}, {"--ssh", "jump.invalid"}, {"--ssh", "user:do_not_emit@jump.invalid"},
		{"--ssh", "user@jump.invalid:65536"}, {"--ssh", "user@jump.invalid:0"},
		{"--ssh-known-hosts", "missing"}, {"--ssh", "user@jump.invalid", "--ssh-known-hosts", "do_not_emit"},
	} {
		_, msg := run(t, "", 2, append([]string{"connections", "add", "test", "--env", "DB_URL"}, flags...)...)
		if strings.Contains(msg, "do_not_emit") || !json.Valid([]byte(msg)) {
			t.Fatal("unsafe SSH usage error")
		}
	}
	run(t, "", 2, "--demo", "ping", "--ssh", "user@host")
	run(t, "", 2, "connections", "add", "test", "--sqlite", "file", "--ssh", "user@host")
	run(t, "sqlite:/file", 2, "connections", "add", "test", "--keyring", "--ssh", "user@host")
	run(t, "", 2, "connections", "list", "--ssh", "user@host")
	out, _ := run(t, "", 0, "connections", "--json")
	if strings.TrimSpace(out) != `{"connections":[]}` {
		t.Fatal("saved an invalid SSH profile")
	}
	out, _ = run(t, "", 0, "--help", "--json")
	for _, flag := range []string{"ssh", "ssh-known-hosts"} {
		if !strings.Contains(out, `"`+flag+`":`) {
			t.Fatal("missing SSH discovery flag")
		}
	}
}

func TestSSHKeyringMigration(t *testing.T) {
	isolatedKeyringCLI(t)
	before := &config.Config{}
	before.AddConnection(config.Connection{
		Name: "old", Host: "db.invalid", Port: 5432, Database: "example",
		Username: "user", Password: t.Name(), SSLMode: "verify-full",
		SSH: &sshtunnel.Config{User: "reader", Host: "jump.invalid"},
	})
	if err := config.Save(before); err != nil {
		t.Fatal(err)
	}
	run(t, "", 0, "connections", "migrate", "old", "--keyring", "--yes")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.ActiveConnection()
	if p == nil || p.Keyring == "" || p.SSH == nil || p.SSH.Address() != "jump.invalid:22" || strings.Contains(readProfileConfig(t), t.Name()) {
		t.Fatal("migration failed to preserve SSH or remove credentials")
	}
	run(t, "", 0, "connections", "remove", "old", "--yes")
}

func TestMachineErrors(t *testing.T) {
	t.Setenv("LAZYDB_DSN", "")
	for _, args := range [][]string{
		{"query"}, {"query", "--limit", "0", "SELECT 1"}, {"query", "a", "b"}, {"describe"},
		{"tables", "--conn", "test", "--dsn", "bad"}, {"unknown"}, {"query", "SELECT 1"},
		{"sql", "--json", "--file", "x", "SELECT 1"}, {"query", "--timeout", "0", "SELECT 1"},
	} {
		_, msg := run(t, "", 2, args...)
		if !json.Valid([]byte(msg)) || !strings.Contains(msg, "\"message\"") {
			t.Errorf("%v: %s", args, msg)
		}
	}
	_, msg := run(t, "", 1, "schemas", "--dsn", "postgres://user:never_print@host:badport/db")
	if !json.Valid([]byte(msg)) || strings.Contains(msg, "never_print") {
		t.Fatal(msg)
	}
}

func checkErrorCode(t *testing.T, msg, code, action string) {
	t.Helper()
	var result struct{ Error map[string]any }
	if err := json.Unmarshal([]byte(msg), &result); err != nil || strings.Count(msg, "\n") != 1 {
		t.Fatal("expected one error object on stderr")
	}
	e := result.Error
	if e["code"] != code || e["action"] != action || e["message"] == nil || e["message"] == "" {
		t.Fatalf("got code %v, action %v, want %s, %s", e["code"], e["action"], code, action)
	}
	if retry, present := e["retryable"]; present != (code == "busy") || present && retry != true {
		t.Fatalf("unexpected retry hint on %s", code)
	}
}

func TestErrorCodes(t *testing.T) {
	isolatedCLI(t)
	saveReportSQL(t, "sample", "SELECT 1")
	path := filepath.Join(t.TempDir(), "private.csv")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		exit         int
		code, action string
		args         []string
	}{
		{2, "invalid_input", "correct_input", []string{"query", "--limit", "0"}},
		{2, "invalid_input", "correct_input", []string{"render", "--json"}},
		{1, "invalid_input", "correct_input", []string{"--demo", "query", "SELECT 1; SELECT 2"}},
		{2, "invalid_profile", "check_profile", []string{"--conn", "missing", "ping"}},
		{1, "invalid_profile", "check_profile", []string{"mcp", "--dsn", "invalid"}},
		{2, "invalid_profile", "check_profile", []string{"--conn", "missing", "report", "run", "sample", "--csv", path}},
		{1, "permission_denied", "check_permissions", []string{"--demo", "query", "WITH x AS (SELECT 1) DELETE FROM orders"}},
		{1, "export_conflict", "choose_new_file", []string{"--demo", "report", "SELECT 1", "--csv", path}},
		{1, "export_conflict", "choose_new_file", []string{"--demo", "report", "run", "sample", "--csv", path}},
		{1, "export_conflict", "choose_new_file", []string{"render", "--csv", path}},
		{1, "timeout", "review_timeout", []string{"--demo", "ping", "--timeout", "1ns"}},
	} {
		input := ""
		if tc.code == "export_conflict" {
			input = `[{"v":"private_value"}]`
		}
		_, msg := run(t, input, tc.exit, tc.args...)
		checkErrorCode(t, msg, tc.code, tc.action)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stdout, stderr bytes.Buffer
	if code := Run(ctx, "test", []string{"ping", "--demo", "--json"}, nil, &stdout, &stderr); code != 1 || stdout.Len() != 0 {
		t.Fatal("expected cancelled command with empty stdout")
	}
	checkErrorCode(t, stderr.String(), "cancelled", "stop")
	checkCLIRecovery(t, stderr.String(), "stop")

	_, msg := run(t, "", 2, "query", "--format", "table", "--limit", "0")
	if msg != "lazydb: --timeout and --limit must be positive\n" {
		t.Fatalf("changed human diagnostic %q", msg)
	}
	out, _ := run(t, "", 0, "--help", "--json")
	if !strings.Contains(out, `"error_codes":["busy","cancelled","connection_failed","export_conflict","export_incomplete","export_unverified","invalid_input","invalid_profile","operation_failed","permission_denied","timeout"]`) {
		t.Error("missing error vocabulary")
	}
}

type brokenReceipt struct{ bytes.Buffer }

func (w *brokenReceipt) Write(b []byte) (int, error) {
	n, _ := w.Buffer.Write(b[:min(8, len(b))])
	return n, io.ErrClosedPipe
}

func TestReportBundleOffline(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv("LAZYDB_AUDIT_DIR", dir)
	receipt, _ := run(t, "SELECT id, 'private' AS email FROM orders", 0, "--demo", "report", "--mask", "email", "--csv", "private.csv", "--json")
	if err := os.WriteFile("private.json", []byte(receipt), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"report", "bundle", "--receipt", "private.json", "--include", "private.csv", "--zip", "private.zip", "--json"}
	run(t, "", 2, append(args, "--reviewed-status", "unknown")...)
	var out, stderr bytes.Buffer
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if code := Run(ctx, "test", args, nil, &out, &stderr); code != 1 || out.Len() != 0 {
		t.Fatal("expected cancellation")
	}
	checkErrorCode(t, stderr.String(), "cancelled", "stop")
	result, _ := run(t, "private", 0, args...)
	doc := readCommandHelp(t, "report bundle")
	form := doc.Forms[0]
	if !form.Flags["include"].Repeatable || !form.Flags["include"].Required || form.Flags["conn"] != nil || form.Flags["mask"] != nil {
		t.Fatal("invalid bundle discovery")
	}
	checkHelpSchema(t, form.Result, result, true)
	var got export.BundleInventory
	if json.Unmarshal([]byte(result), &got) != nil || got.RowCount != 7 || got.Metadata.Completeness != "complete" ||
		!slices.Equal(got.Metadata.MaskedColumns, []int{1}) || strings.Contains(result, "private") {
		t.Fatal("unexpected bundle result", result)
	}
	_, msg := run(t, "", 1, args...)
	checkErrorCode(t, msg, "export_conflict", "choose_new_file")
	checkHelpSchema(t, doc.ErrorSchema, msg, true)
	log, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil || strings.Contains(string(log)+msg, "private") || !bytes.Contains(log, []byte(`"action":"report bundle","profile":"none"`)) {
		t.Fatal("unexpected bundle diagnostics or audit metadata", err)
	}
}

func TestReportBrokenStdout(t *testing.T) {
	isolatedCLI(t)
	path := filepath.Join(t.TempDir(), "rows.csv")
	args := []string{"--demo", "report", "--csv", path, "--json"}
	var stdout brokenReceipt
	var stderr bytes.Buffer
	if code := Run(t.Context(), "test", args, strings.NewReader("SELECT 1 AS id"), &stdout, &stderr); code != 1 ||
		stdout.Len() == 0 || json.Valid(stdout.Bytes()) {
		t.Fatal("expected failure after a partial stdout write")
	}
	checkErrorCode(t, stderr.String(), "operation_failed", "stop")
	checkCLIRecovery(t, stderr.String(), "inspect_outputs")

	// Receipt delivery happens after the completed file is closed. A retry
	// must still treat that path as occupied.
	_, msg := run(t, "SELECT 2 AS id", 1, args...)
	checkErrorCode(t, msg, "export_conflict", "choose_new_file")
	checkCLIRecovery(t, msg, "inspect_outputs")
	if data, err := os.ReadFile(path); err != nil || string(data) != "\"id\"\n\"1\"\n" {
		t.Fatal("lost the completed file after a receipt error or retry")
	}
}

func TestPostgresErrorFieldsAndRedaction(t *testing.T) {
	pg := &pgconn.PgError{Code: "42501", Message: "private_value", Hint: "private_hint", Position: 7}
	var stderr bytes.Buffer
	report(&stderr, true, 1, pg)
	checkErrorCode(t, stderr.String(), "permission_denied", "check_permissions")
	for _, key := range []string{`"message":"private_value"`, `"hint":"private_hint"`, `"position":7`, `"sqlstate":"42501"`} {
		if !strings.Contains(stderr.String(), key) {
			t.Errorf("missing %s", key)
		}
	}
	stderr.Reset()
	report(&stderr, true, 1, templateRunError(t.Context(), pg))
	checkErrorCode(t, stderr.String(), "permission_denied", "check_permissions")
	if strings.Contains(stderr.String(), "private") || strings.Contains(stderr.String(), "sqlstate") {
		t.Fatal("template exposed driver details")
	}
	stderr.Reset()
	pg.Code = "40P01"
	report(&stderr, true, 1, pg)
	checkErrorCode(t, stderr.String(), "busy", "retry")
	stderr.Reset()
	pg.Code = "08006"
	report(&stderr, true, 1, pg)
	checkErrorCode(t, stderr.String(), "connection_failed", "reconnect")
}

func TestWatchTerminalContract(t *testing.T) {
	isolatedCLI(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"watch", "--key", "id"}, "interval"},
		{[]string{"watch", "--interval", "1s"}, "key"},
		{[]string{"watch", "--key", "id", "--interval", "999ms"}, "interval"},
		{[]string{"watch", "--key", "id", "--interval", "61m"}, "interval"},
		{[]string{"watch", "--key", "id", "--interval", "private"}, "flag"},
		{[]string{"watch", "--key", "id", "--key", "id", "--interval", "1s"}, "distinct"},
		{[]string{"watch", "--key", "", "--interval", "1s"}, "nonempty"},
		{[]string{"watch", "--key", "id", "--interval", "1s", "--interval", "2s"}, "duplicate"},
		{[]string{"watch", "--key", "id", "--interval", "1s", "--limit", "1001"}, "limit"},
		{[]string{"watch", "--key", "id", "--interval", "1s", "--timeout", "6m"}, "timeout"},
		{[]string{"watch", "--key", "id", "--interval", "1s", "--json"}, "format"},
		{[]string{"watch", "--key", "id", "--interval", "1s", "SELECT 'private'"}, "usage"},
		{[]string{"watch", "--key", "id", "--interval", "1s", "--conn", "private"}, "terminal output"},
		{[]string{"watch", "--key", "id", "--interval", "1s", "-f", "private"}, "terminal output"},
		{[]string{"query", "--interval", "1s"}, "watch"},
		{[]string{"diff", "a", "b", "--key", "id", "--interval", "1s"}, "watch"},
	} {
		_, msg := run(t, "SELECT 'private'", 2, tc.args...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") || !strings.Contains(msg, tc.want) {
			t.Errorf("%v: %s", tc.args, msg)
		}
	}
	out, _ := run(t, "", 0, "watch", "--help", "--json")
	var help struct {
		Watch struct {
			ReadOnly bool `json:"read_only"`
			Terminal bool `json:"terminal_only"`
			MaxRows  int  `json:"max_rows"`
		}
		Flags map[string]any
	}
	if json.Unmarshal([]byte(out), &help) != nil || !help.Watch.ReadOnly || !help.Watch.Terminal || help.Watch.MaxRows != watchMaxRows || help.Flags["interval"] == nil {
		t.Fatal("missing watch discovery")
	}
	out, _ = run(t, "", 0, "--help")
	if !strings.Contains(out, "watch --interval DURATION --key COLUMN") {
		t.Fatal("watch missing from terminal help")
	}
}

func TestHumanRowCounts(t *testing.T) {
	isolatedCLI(t)
	const sql = "SELECT id FROM orders ORDER BY id"
	out, _ := run(t, sql, 0, "--demo", "query", "--limit", "1", "--format", "table")
	if !strings.Contains(out, "1 row shown · truncated") {
		t.Fatal(out)
	}
	for _, tc := range []struct{ query, want string }{
		{"SELECT 1 WHERE 0", "0 rows · complete"},
		{"SELECT 1", "1 row · complete"},
		{sql, "1 row · truncated by --limit"},
	} {
		path := filepath.Join(t.TempDir(), "one.csv")
		out, _ := run(t, tc.query, 0, "--demo", "report", "--csv", path, "--limit", "1", "--format", "table")
		if !strings.HasPrefix(out, tc.want+"\n") {
			t.Fatal(out)
		}
	}
}

func TestReportDirectoryReceipts(t *testing.T) {
	isolatedCLI(t)
	saveReportSQL(t, "Sales_Q4", "SELECT id, {{note:text}} AS label FROM orders ORDER BY id")
	dir := filepath.Join(t.TempDir(), "private", "São Paulo 東京")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	args := []string{"--demo", "report", "run", "Sales_Q4", "--param", "note=private-value", "--output-dir", dir, "--output-format", "html"}
	out, _ := run(t, "", 0, append(args, "--output-format", "csv", "--title", "Summary", "--mask", "label", "--limit", "2", "--json")...)
	var receipt export.Summary
	want := &export.Metadata{Scope: "query_result", Completeness: "incomplete", Limit: 2, OutputTruncated: true, MaskedColumns: []int{1}}
	if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt.RowCount != 2 || !receipt.Truncated ||
		len(receipt.Files) != 2 || strings.Contains(out, "private-value") || !reflect.DeepEqual(receipt.Metadata, want) {
		t.Fatal(out)
	}
	base, ok := strings.CutSuffix(receipt.Files[0], ".csv")
	if !ok || !strings.HasPrefix(base, filepath.Join(dir, "Sales_Q4-")) || receipt.Files[1] != base+".html" {
		t.Fatal(receipt.Files)
	}
	for _, path := range receipt.Files {
		data, err := os.ReadFile(path)
		if err != nil || bytes.Count(data, []byte("[REDACTED]")) != 2 || bytes.Contains(data, []byte("private")) ||
			(path == receipt.Files[1] && !bytes.Contains(data, []byte("Summary"))) {
			t.Fatalf("unexpected contents for %s, err %v", path, err)
		}
	}
	out, _ = run(t, "", 0, append(args, "--format", "table")...)
	path, ok := strings.CutPrefix(out, "7 rows · complete\n")
	if !ok || !strings.HasPrefix(path, filepath.Join(dir, "Sales_Q4-")) || !strings.HasSuffix(path, ".html\n") || strings.Contains(out, "private-value") {
		t.Fatal(out)
	}
	_, msg := run(t, "", 2, append(args, "--csv", "private.csv", "--json")...)
	if !json.Valid([]byte(msg)) || !strings.Contains(msg, "--output-dir") || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
}

func TestFileReceiptMetadata(t *testing.T) {
	isolatedCLI(t)
	out, _ := run(t, "", 0, "--help", "--json")
	var guide struct {
		Report struct{ Result []string }
		Render struct {
			FileResult []string `json:"file_result"`
		}
		FileReceipt map[string]string `json:"file_receipt"`
	}
	if err := json.Unmarshal([]byte(out), &guide); err != nil || !slices.Contains(guide.Report.Result, "metadata") ||
		!slices.Equal(guide.Report.Result, guide.Render.FileResult) || guide.FileReceipt["completeness"] == "" || guide.FileReceipt["masked_columns"] == "" {
		t.Fatal("missing export receipt discovery", err)
	}
	for _, tc := range []struct {
		name, input string
		args        []string
		count       int
		want        export.Metadata
	}{
		{"exact query", "SELECT 1 AS n", []string{"--demo", "report", "--limit", "1"}, 1,
			export.Metadata{Scope: "query_result", Completeness: "complete", Limit: 1, MaskedColumns: []int{}}},
		{"one past cap", "SELECT id FROM orders LIMIT 2", []string{"--demo", "report", "--limit", "1"}, 1,
			export.Metadata{Scope: "query_result", Completeness: "incomplete", Limit: 1, OutputTruncated: true, MaskedColumns: []int{}}},
		{"empty masked query", "SELECT 1 AS secret, NULL AS SECRET WHERE 0", []string{"--demo", "report", "--mask", "secret,SECRET"}, 0,
			export.Metadata{Scope: "query_result", Completeness: "complete", MaskedColumns: []int{0, 1}}},
		{"exact supplied rows", `{"columns":["n"],"rows":[[1]],"truncated":false}`, []string{"render", "--limit", "1"}, 1,
			export.Metadata{Scope: "supplied_rows", Completeness: "complete", Limit: 1, InputTruncated: new(false), MaskedColumns: []int{}}},
		{"empty supplied rows", `{"columns":["n"],"rows":[],"truncated":false}`, []string{"render"}, 0,
			export.Metadata{Scope: "supplied_rows", Completeness: "complete", InputTruncated: new(false), MaskedColumns: []int{}}},
		{"upstream only", `{"truncated":true,"columns":["n"],"rows":[[1]]}`, []string{"render", "--limit", "1"}, 1,
			export.Metadata{Scope: "supplied_rows", Completeness: "incomplete", Limit: 1, InputTruncated: new(true), MaskedColumns: []int{}}},
		{"both cuts", `{"columns":["n"],"rows":[[1],[2]],"truncated":true}`, []string{"render", "--limit", "1"}, 1,
			export.Metadata{Scope: "supplied_rows", Completeness: "incomplete", Limit: 1, InputTruncated: new(true), OutputTruncated: true, MaskedColumns: []int{}}},
		{"local only", `{"columns":["n"],"rows":[[1],[2]],"truncated":false}`, []string{"render", "--limit", "1"}, 1,
			export.Metadata{Scope: "supplied_rows", Completeness: "incomplete", Limit: 1, InputTruncated: new(false), OutputTruncated: true, MaskedColumns: []int{}}},
		{"no producer flag", `{"columns":["n"],"rows":[],"row_count":0}`, []string{"render"}, 0,
			export.Metadata{Scope: "supplied_rows", Completeness: "unknown", MaskedColumns: []int{}}},
		{"CSV header", "n\n", []string{"render", "--input", "csv"}, 0,
			export.Metadata{Scope: "supplied_rows", Completeness: "unknown", MaskedColumns: []int{}}},
		{"array", `[{"n":1}]`, []string{"render", "--limit", "1"}, 1,
			export.Metadata{Scope: "supplied_rows", Completeness: "unknown", Limit: 1, MaskedColumns: []int{}}},
		{"JSONL", `{"n":1}`, []string{"render", "--input", "jsonl"}, 1,
			export.Metadata{Scope: "supplied_rows", Completeness: "unknown", MaskedColumns: []int{}}},
		{"bounded JSONL", "{\"n\":1}\n{\"n\":2}\n", []string{"render", "--input", "jsonl", "--limit", "1"}, 1,
			export.Metadata{Scope: "supplied_rows", Completeness: "incomplete", Limit: 1, OutputTruncated: true, MaskedColumns: []int{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "output.csv")
			args := append(tc.args, "--csv", path, "--json")
			out, _ := run(t, tc.input, 0, args...)
			var got export.Summary
			if err := json.Unmarshal([]byte(out), &got); err != nil || got.RowCount != tc.count ||
				got.Truncated != (tc.want.Completeness == "incomplete") || !slices.Equal(got.Files, []string{path}) ||
				!reflect.DeepEqual(got.Metadata, &tc.want) || !strings.Contains(out, `"output_truncated":`) || !strings.Contains(out, `"limit":`) {
				t.Fatalf("unexpected receipt %s: %v", out, err)
			}
			data, err := os.ReadFile(path)
			if err != nil || bytes.Count(data, []byte("\n")) != tc.count+1 || bytes.Contains(data, []byte(`"2"`)) {
				t.Fatalf("unexpected CSV %q: %v", data, err)
			}

			// Strict mode must use exactly the same verdict as the receipt.
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			args = append(args, "--require-complete")
			if tc.want.Completeness == "complete" {
				strict, _ := run(t, tc.input, 0, args...)
				if file, err := os.ReadFile(path); err != nil || strict != out || !bytes.Equal(data, file) {
					t.Fatal("strict mode changed a complete export", strict, err)
				}
				return
			}
			_, msg := run(t, tc.input, 1, args...)
			code := "export_incomplete"
			if tc.want.Completeness == "unknown" {
				code = "export_unverified"
			}
			checkErrorCode(t, msg, code, "review_completeness")
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("rejected file remains", err)
			}
		})
	}
}

const analysisFixture = `{"columns":["email","email","city","total"],"rows":[["secret",null,"Belém",1.20],["","secret","",null]],"row_count":2,"truncated":true,"sql":"private","dsn":"private","source":"/private","metadata":{"masked_columns":[2]},"next_page_token":"private"}`

func saveAnalysisFixture(t *testing.T) string {
	t.Helper()
	out, _ := run(t, analysisFixture, 0, "analysis", "save", "--mask", "Email", "--json")
	var m struct{ ID string }
	if json.Unmarshal([]byte(out), &m) != nil || len(m.ID) != 32 {
		t.Fatal(out)
	}
	return m.ID
}

func TestOpenSavedAnalysisCLI(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", "")
	id := saveAnalysisFixture(t)
	expected, _ := run(t, "", 0, "analysis", "inspect", id, "--json")
	for _, flags := range [][]string{{"--json"}, {"--format", "json"}} {
		out, _ := run(t, "ignored stdin", 0, append([]string{"open", id}, flags...)...)
		if out != expected || strings.Contains(out, "email") || strings.Contains(out, "Belém") || strings.Contains(out, "secret") {
			t.Fatal(out)
		}
		checkHelpSchema(t, readCommandHelp(t, "open").Forms[0].Result, out, true)
	}
	for _, args := range [][]string{
		{}, {id}, {id, "--format", "table"}, {id, "--json=false"}, {"../private", "--json"}, {id, id, "--json"},
		{id, "--json", "--conn", "private"}, {id, "--json", "--demo"}, {id, "--json", "-f", "private"},
		{id, "--json", "--mask", "private"}, {id, "--json", "--json"}, {id, "--json", "--unknown=private"},
	} {
		_, msg := run(t, "", 2, append([]string{"open"}, args...)...)
		if strings.Contains(msg, "private") || strings.Contains(msg, id) || strings.Contains(msg, "secret") {
			t.Fatal(msg)
		}
	}
}

func TestOpenSavedAnalysisErrors(t *testing.T) {
	isolatedCLI(t)
	live := saveAnalysisFixture(t)
	check := func(id, want string) {
		t.Helper()
		_, msg := run(t, "", 1, "open", id, "--json")
		if !strings.Contains(msg, want) || strings.Contains(msg, id) || strings.Contains(msg, "Belém") || strings.Contains(msg, "secret") {
			t.Fatal(msg)
		}
		checkHelpSchema(t, readCommandHelp(t, "open").ErrorSchema, msg, true)
	}
	check(strings.Repeat("0", 32), "not found")
	out, _ := run(t, analysisFixture, 0, "analysis", "save", "--mask", "email", "--ttl", "1s", "--json")
	var short struct {
		ID      string
		Expires time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal([]byte(out), &short); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Until(short.Expires))
	check(short.ID, "expired")
	run(t, "", 0, "open", live, "--json")
	path, err := config.Path()
	if err != nil || os.Remove(filepath.Join(filepath.Dir(path), "analyses", "results.key")) != nil {
		t.Fatal("cannot remove test key")
	}
	check(live, "unreadable")
}

func TestAnalysisOfflineCLI(t *testing.T) {
	isolatedCLI(t)
	path, err := config.Path()
	if err != nil || os.MkdirAll(filepath.Dir(path), 0700) != nil || os.WriteFile(path, []byte("private invalid config"), 0600) != nil {
		t.Fatal("set up unusable config")
	}
	run(t, `{"rows":[],"columns":["name"],"truncated":false}`, 0, "render", "--json")
	run(t, "", 0, "analysis", "prune")
	_, msg := run(t, "", 1, "analysis", "read", strings.Repeat("0", 32))
	if !strings.Contains(msg, "not found") {
		t.Fatal(msg)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "analyses")); !os.IsNotExist(err) {
		t.Fatal("created storage before save")
	}
	out, _ := run(t, analysisFixture, 0, "analysis", "save", "--mask", "email", "--mask", "EMAIL", "--ttl", "3m", "--json")
	var m struct {
		ID           string
		Captured     time.Time `json:"captured_at"`
		Expires      time.Time `json:"expires_at"`
		Count        int       `json:"row_count"`
		Masked       []int     `json:"masked_columns"`
		Truncated    bool
		Completeness string
	}
	if json.Unmarshal([]byte(out), &m) != nil || len(m.ID) != 32 || m.Count != 2 || !slices.Equal(m.Masked, []int{0, 1}) ||
		m.Expires.Sub(m.Captured) != 3*time.Minute || !m.Truncated || m.Completeness != "incomplete" {
		t.Fatal(out)
	}
	inspect, _ := run(t, "", 0, "analysis", "inspect", m.ID, "--json")
	human, _ := run(t, "", 0, "analysis", "inspect", m.ID, "--format", "table")
	if inspect != out || !strings.Contains(human, "incomplete") || !strings.Contains(human, "[0 1]") {
		t.Fatal(inspect, human)
	}
	rows, _ := run(t, "", 0, "analysis", "read", m.ID, "--json")
	for _, forbidden := range []string{"private", "secret", "email", "Belém", "rows\":["} {
		if strings.Contains(inspect+human, forbidden) {
			t.Fatal("unexpected metadata", forbidden)
		}
	}
	if rows != `{"columns":["email","email","city","total"],"row_count":2,"rows":[["[REDACTED]",null,"Belém","1.20"],["[REDACTED]","[REDACTED]","",null]],"truncated":true}`+"\n" {
		t.Fatal(rows)
	}
	if rendered, _ := run(t, rows, 0, "render", "--json"); rendered != rows {
		t.Fatal(rendered)
	}
	stats, _ := run(t, rows, 0, "stats", "--column", "total", "--metrics", "sum", "--json")
	if !strings.Contains(stats, `"truncated":true`) || !strings.Contains(stats, `"sum":"1.2"`) {
		t.Fatal(stats)
	}
	table, _ := run(t, "", 0, "analysis", "read", m.ID, "--format", "table")
	if !strings.Contains(table, "[REDACTED]") || !strings.Contains(table, "truncated") {
		t.Fatal(table)
	}
	run(t, "", 0, "analysis", "delete", m.ID)
	run(t, "", 1, "analysis", "inspect", m.ID)
}

func TestAnalysisCLIValidation(t *testing.T) {
	isolatedCLI(t)
	for _, args := range [][]string{
		{"save", "extra"}, {"save", "--ttl", "0s"}, {"save", "--ttl", "2h"}, {"save", "--ttl", "private"},
		{"save", "--mask", "private"}, {"save", "--mask", ""}, {"save", "--demo"}, {"save", "-f", "private"},
		{"save", "--conn", "private"}, {"save", "--limit", "10"}, {"save", "--ttl", "3m", "--ttl", "4m"},
		{"save", "--format", "csv"}, {"inspect"}, {"inspect", "../private"}, {"read", "private", "extra"},
		{"delete", strings.Repeat("a", 32), "--mask", "private"}, {"prune", "private"}, {"private"},
	} {
		_, msg := run(t, analysisFixture, 2, append([]string{"analysis", "--json"}, args...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") || strings.Contains(msg, "secret") {
			t.Fatal(msg)
		}
	}
	for _, input := range []string{
		`[{"email":"secret"}]`, `{"columns":["email"],"rows":[["secret"]]}`,
		`{"columns":["email"],"rows":[],"truncated":false,"truncated":true}`,
		`{"columns":["email"],"rows":[["secret",null]],"truncated":false}`,
		`{"columns":["email"],"rows":[],"truncated":false,"row_count":1}`,
	} {
		_, msg := run(t, input, 2, "analysis", "save", "--json")
		if strings.Contains(msg, "secret") {
			t.Fatal(msg)
		}
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("created configuration on bad input")
	}
}

func TestAnalysisTableLimitPreservesFullJSON(t *testing.T) {
	isolatedCLI(t)
	input := `{"columns":["value"],"truncated":false,"rows":[` + strings.Repeat(`["a"],`, defaultLimit) + `["tail"]]}`
	out, _ := run(t, input, 0, "analysis", "save", "--json")
	var saved struct{ ID string }
	if json.Unmarshal([]byte(out), &saved) != nil || !strings.Contains(out, `"masked_columns":[]`) {
		t.Fatal(out)
	}
	table, _ := run(t, "", 0, "analysis", "read", saved.ID, "--format", "table")
	rows, _ := run(t, "", 0, "analysis", "read", saved.ID, "--json")
	if !strings.Contains(table, "truncated") || strings.Contains(table, "tail") ||
		!strings.Contains(rows, "tail") || !strings.Contains(rows, `"truncated":false`) {
		t.Fatal("table preview changed the saved result")
	}
}

func TestRenderFileReceiptError(t *testing.T) {
	isolatedCLI(t)
	dir := t.TempDir()
	_, msg := run(t, `{"columns":["id"],"rows":[],"truncated":true}`, 1, "render",
		"--csv", filepath.Join(dir, "a.csv"), "--html", filepath.Join(dir, "b.html"), "--mask", "private-alias", "--json")
	if !json.Valid([]byte(msg)) || strings.Contains(msg, "private-alias") || strings.Contains(msg, "metadata") {
		t.Fatal("unsafe masking failure", msg)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("failed render left files", files, err)
	}
}

func TestExplainCLI(t *testing.T) {
	isolatedCLI(t)
	// Evaluating abs would overflow. Only the plan should be requested.
	const sql = `SELECT abs(-9223372036854775808),
		(SELECT sum(total) FROM orders WHERE orders.customer_id = c.customer_id)
		FROM customers c; -- end`
	path := filepath.Join(t.TempDir(), "query.sql")
	if err := os.WriteFile(path, []byte(sql), 0600); err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, "", 0, "--demo", "explain", "--file", path, "--json")
	type node struct {
		ID, Parent int
		Detail     string
		Children   []node
	}
	var result struct {
		Driver    string
		Plan      []node
		Truncated *bool
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.Driver != "sqlite" ||
		result.Truncated == nil || *result.Truncated || len(result.Plan) != 2 {
		t.Fatalf("plan = %s, %v", out, err)
	}
	sub := result.Plan[1]
	if !strings.Contains(sub.Detail, "SUBQUERY") || sub.ID == 0 || len(sub.Children) != 1 ||
		sub.Children[0].Parent != sub.ID || !strings.Contains(sub.Children[0].Detail, "orders_customer") {
		t.Fatalf("missing nested index search: %s", out)
	}
	for _, args := range [][]string{{}, {"-f", "-", "--format", "json"}, {sql, "--json"}} {
		got, _ := run(t, sql, 0, append([]string{"--demo", "explain"}, args...)...)
		if got != out {
			t.Fatalf("%v: different plan %s", args, got)
		}
	}
	tree, _ := run(t, sql, 0, "--demo", "explain", "--format", "table")
	if !strings.Contains(tree, "\n   └─ SEARCH orders") || strings.Contains(tree, "abs(") {
		t.Fatal(tree)
	}
	_, msg := run(t, "DELETE FROM orders", 1, "--demo", "explain", "--format", "table")
	if !strings.HasPrefix(msg, "lazydb: ") || !strings.Contains(msg, "SELECT or VALUES") {
		t.Fatal(msg)
	}
}

func TestReportPreviewOutput(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	saveReportSQL(t, "orders", `SELECT id, {{note:text}} AS label, '' AS Label, NULL AS label
		FROM orders ORDER BY id`)
	args := []string{"--demo", "report", "preview", "orders", "--param", "note=private", "--mask", "LABEL", "--limit", "1"}
	out, _ := run(t, "ignored", 0, args...)
	if strings.TrimSpace(out) != `{"columns":["id","label","Label","label"],"row_count":1,"rows":[["101","[REDACTED]","[REDACTED]",null]],"truncated":true}` {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, append(args, "--format", "table")...)
	if strings.Contains(out, "private") || strings.Contains(out, "SELECT") || strings.Count(out, "[REDACTED]") != 2 ||
		!strings.Contains(out, "NULL") || !strings.Contains(out, "Preview · 1 row shown · truncated") {
		t.Fatal(out)
	}
	_, msg := run(t, "", 1, append(args, "--mask", "private-alias", "--json")...)
	if !json.Valid([]byte(msg)) || !strings.Contains(msg, "entry 2") || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
		t.Fatal("preview left files", entries, err)
	}
}

func TestParquetReceiptsAndErrors(t *testing.T) {
	isolatedCLI(t)
	dir := t.TempDir()
	csv, xlsx, path := filepath.Join(dir, "out.csv"), filepath.Join(dir, "out.xlsx"), filepath.Join(dir, "out.parquet")
	args := []string{"--demo", "report", "--csv", csv, "--xlsx", xlsx, "--parquet", path, "--limit", "1", "--json"}
	_, msg := run(t, "SELECT 'private' AS a, 2 AS a", 1, args...)
	if !json.Valid([]byte(msg)) || !strings.Contains(msg, "duplicate Parquet") || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
	out, _ := run(t, "SELECT id FROM orders ORDER BY id", 0, args...)
	var receipt struct {
		RowCount  int `json:"row_count"`
		Truncated bool
		Files     []string
	}
	if json.Unmarshal([]byte(out), &receipt) != nil || receipt.RowCount != 1 || !receipt.Truncated || !slices.Equal(receipt.Files, []string{csv, xlsx, path}) {
		t.Fatal(out)
	}
	for _, args := range [][]string{
		{"query", "--demo", "SELECT 1", "--parquet", path},
		{"render", "--parquet", "-"}, {"render", "--parquet", "", "--csv", csv},
		{"render", "--parquet", path, "--title", "needs HTML"},
		{"report", "--demo", "SELECT 1", "--parquet", path, "--xlsx", path},
	} {
		_, msg := run(t, "", 2, append(args, "--json")...)
		if !json.Valid([]byte(msg)) {
			t.Fatal(msg)
		}
	}
}

func TestResultFormats(t *testing.T) {
	r := &db.QueryResult{Columns: []string{"a", "a", "b", "c"}, Rows: [][]string{{"", "NULL", "", "a,\nβ"}}, Nulls: [][]bool{{true, false, false, false}}, Truncated: true}
	var out, stderr bytes.Buffer
	p := printer{out: &out, err: &stderr, machine: true}
	if err := p.query("SELECT", r, 0); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "{\"columns\":[\"a\",\"a\",\"b\",\"c\"],\"row_count\":1,\"rows\":[[null,\"NULL\",\"\",\"a,\\nβ\"]],\"truncated\":true}\n"; got != want {
		t.Fatalf("got %q", got)
	}
	out.Reset()
	p.csv, p.machine = true, false
	if err := p.query("SELECT", r, 0); err != nil {
		t.Fatal(err)
	}
	if out.String() != "a,a,b,c\n,NULL,,\"a,\nβ\"\n" || !strings.Contains(stderr.String(), "truncated") {
		t.Fatalf("CSV %q, warning %s", out.String(), stderr.String())
	}
}

func TestQueryBudgetCLI(t *testing.T) {
	isolatedCLI(t)
	const sql = `SELECT '東京' AS "é", NULL AS "é", '' AS x, 'NULL' AS y
		UNION ALL SELECT printf('%500s',''), NULL, '', 'NULL'
		UNION ALL SELECT 'small', NULL, '', 'NULL'`
	raw, _ := run(t, sql, 0, "--demo", "query", "--budget", "200", "--json")
	var result export.QueryJSON
	if json.Unmarshal([]byte(raw), &result) != nil || result.Budget != 200 || result.Estimated != len(raw) || len(raw) > 200 ||
		!result.Truncated || result.LimitedBy != "budget" || result.RowCount != 1 || result.NextPageToken != "" ||
		!slices.Equal(result.Columns, []string{"é", "é", "x", "y"}) || !strings.Contains(raw, `"rows":[["東京",null,"","NULL"]]`) {
		t.Fatal(raw)
	}
	// The metadata must not hide truncation from an offline consumer.
	rendered, _ := run(t, raw, 0, "render", "--json")
	if rendered != "{\"columns\":[\"é\",\"é\",\"x\",\"y\"],\"row_count\":1,\"rows\":[[\"東京\",null,\"\",\"NULL\"]],\"truncated\":true}\n" {
		t.Fatal(rendered)
	}
	form := readCommandHelp(t, "query").Forms[0]
	if b := form.Flags["budget"]; b == nil || b.Minimum == nil || *b.Minimum != 1 || b.Default != "" {
		t.Fatal("missing opt-in query budget")
	}
	checkHelpSchema(t, form.Result, raw, true)
	checkHelpSchema(t, form.Result, strings.Replace(raw, `"truncated":true`, `"truncated":false`, 1), false)
	checkHelpSchema(t, form.Result, strings.Replace(raw, `"rows":`, `"next_page_token":"x","rows":`, 1), false)
	guide, _ := run(t, "", 0, "--help", "--json")
	if !strings.Contains(guide, `"query_budget":`) || !strings.Contains(guide, "limited_by") {
		t.Fatal("missing query budget in global guide")
	}
	_, msg := run(t, "SELECT 'private_value' AS private_name", 1, "--demo", "query", "--budget", "1", "--json")
	if !strings.Contains(msg, "invalid_input") || !strings.Contains(msg, "increase the budget") || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
	checkHelpSchema(t, readCommandHelp(t, "query").ErrorSchema, msg, true)
}

func TestQueryPagingCLI(t *testing.T) {
	isolatedCLI(t)
	const sql = "SELECT status, id FROM orders ORDER BY status, id"
	guide, _ := run(t, "", 0, "--help", "--json")
	for _, name := range []string{"query_paging", "page-token", "next_page_token"} {
		if !strings.Contains(guide, name) {
			t.Errorf("missing paging help for %s", name)
		}
	}
	out, _ := run(t, sql, 0, "query", "--demo", "--limit", "2")
	if strings.Contains(out, "next_page_token") || !strings.Contains(out, `"truncated":true`) {
		t.Fatal("unpaged query contract changed")
	}
	out, _ = run(t, sql, 0, "query", "--demo", "--page", "--limit", "2")
	var first struct {
		Token     string `json:"next_page_token"`
		Count     int    `json:"row_count"`
		Truncated bool   `json:"truncated"`
	}
	if json.Unmarshal([]byte(out), &first) != nil || first.Token == "" || first.Count != 2 || !first.Truncated {
		t.Fatal("missing first query page")
	}
	out, _ = run(t, "", 0, "query", "--demo", "--page-token", first.Token, "--json", sql)
	if out != `{"columns":["status","id"],"row_count":5,"rows":[["paid","104"],["paid","106"],["pending","105"],["shipped","103"],["shipped","107"]],"truncated":false}`+"\n" {
		t.Fatal("unexpected last query page")
	}
	for _, args := range [][]string{
		{"query", "--page-token", ""}, {"query", "--page", "--limit", "201"},
		{"query", "--page", "--format", "table"}, {"query", "--page", "--format", "csv"},
		{"tables", "--page"}, {"mcp", "--page-token", "private_value"},
	} {
		_, msg := run(t, sql, 2, append([]string{"--demo"}, args...)...)
		if strings.Contains(msg, "private_value") {
			t.Error("usage error echoed page token")
		}
	}
	for _, args := range [][]string{
		{"--page", "SELECT status FROM orders ORDER BY status"},
		{"--page-token", first.Token, sql + " DESC"}, {"--page-token", "private_value", sql},
	} {
		_, msg := run(t, "", 1, append([]string{"query", "--demo"}, args...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, first.Token) || strings.Contains(msg, "private_value") {
			t.Error("unsafe paging error")
		}
	}
}

func TestCLIWithPostgres(t *testing.T) {
	dsn := os.Getenv("LAZYDB_TEST_DSN")
	if dsn == "" {
		t.Skip("set LAZYDB_TEST_DSN to run PostgreSQL tests")
	}
	t.Setenv("LAZYDB_DSN", dsn)
	out, _ := run(t, "select generate_series(1, 4) as i", 0, "query", "--limit", "2")
	if !strings.Contains(out, `"rows":[["1"],["2"]],"truncated":true`) {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, "query", "select 1 as id where false", "--json")
	if !strings.Contains(out, `"rows":[]`) {
		t.Fatal(out)
	}
	_, msg := run(t, "", 1, "query", "select 1/0", "--json")
	if !strings.Contains(msg, `"sqlstate":"22012"`) || !strings.Contains(msg, `"category":"division_by_zero"`) {
		t.Fatal(msg)
	}
	_, msg = run(t, "SELECT '東京',\n  missing_column\n", 1, "query", "--json")
	if strings.Contains(msg, "missing_column") || !strings.Contains(msg, `"category":"missing_object"`) ||
		!strings.Contains(msg, `"position":16`) || !strings.Contains(msg, `"line":2`) || !strings.Contains(msg, `"column":3`) {
		t.Fatal(msg)
	}
	for _, args := range [][]string{{"schemas"}, {"databases"}, {"tables"}, {"describe", "pg_catalog", "pg_class"}} {
		out, _ = run(t, "", 0, args...)
		if !json.Valid([]byte(out)) {
			t.Errorf("%v: %s", args, out)
		}
	}
}

func TestConfigCommands(t *testing.T) {
	for _, env := range []string{"HOME", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(env, t.TempDir())
	}
	t.Setenv("LAZYDB_DSN", "invalid")
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, "", 0, "config", "path", "--format", "table")
	if strings.TrimSpace(out) != path {
		t.Fatal(out)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("config path created a file")
	}
	cfg := &config.Config{Appearance: config.Appearance{Theme: "terminal"}, Connections: []config.Connection{{Password: "secret"}}}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	out, _ = run(t, "", 0, "config", "check", "--json")
	if out != "{\"valid\":true}\n" {
		t.Fatal(out)
	}
	cfg.Appearance.Colors = map[string]string{"accent": "secret"}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	_, msg := run(t, "", 2, "config", "check", "--json")
	if strings.Contains(msg, "secret") || !strings.Contains(msg, "appearance.colors.accent") {
		t.Fatal(msg)
	}
	run(t, "", 0, "--demo", "query", "SELECT 1", "--json")
	run(t, "", 2, "config", "check", "--demo")
	run(t, "", 2, "config", "edit")
}

func TestDoctorCLI(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", "unsupported://do_not_emit")
	out, _ := run(t, "", 0, "doctor")
	if !strings.Contains(out, `"ok":true`) || !strings.Contains(out, `"name":"ping","status":"skipped"`) || strings.Contains(out, "do_not_emit") {
		t.Fatal("expected offline JSON by default")
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("doctor created configuration")
	}
	out, _ = run(t, "", 0, "--demo", "doctor", "--ping", "--format", "table")
	if !strings.Contains(out, "sqlite") || !strings.Contains(out, "Connection succeeded") || strings.Contains(out, "orders") {
		t.Fatal("expected the driver and ping result only")
	}
	for _, format := range []string{"table", "json"} {
		_, msg := run(t, "", 1, "doctor", "--ping", "--dsn", "postgres://user:do_not_emit@host:badport/db", "--format", format)
		if strings.Contains(msg, "do_not_emit") || !strings.Contains(msg, "lazydb drivers") || json.Valid([]byte(msg)) != (format == "json") {
			t.Fatal("missing or unsafe driver diagnostic")
		}
	}
	for _, args := range [][]string{
		{"doctor", "--ping"}, {"doctor", "ping"}, {"doctor", "--demo"}, {"doctor", "--timeout", "1s"},
		{"doctor", "--ping", "--conn", ""}, {"doctor", "--ping", "--conn", "work", "--demo"},
		{"doctor", "--ping", "--dsn", "do_not_emit", "--dsn", "demo:"}, {"doctor", "--ping=do_not_emit"},
		{"doctor", "--timeout=do_not_emit"}, {"doctor", "--format", "csv"}, {"ping", "--ping", "--demo"},
	} {
		_, msg := run(t, "", 2, append([]string{"--json"}, args...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "do_not_emit") {
			t.Fatal("expected a safe usage error")
		}
	}
	out, _ = run(t, "", 0, "--help", "--json")
	var guide struct {
		Doctor struct {
			Offline bool `json:"offline_by_default"`
			Targets []string
		}
		Flags map[string]any
	}
	if json.Unmarshal([]byte(out), &guide) != nil || !guide.Doctor.Offline || len(guide.Doctor.Targets) != 4 || guide.Flags["ping"] == nil || !strings.Contains(out, `"name":"doctor"`) {
		t.Fatal("missing doctor discovery")
	}
}

func TestPaletteSettingsStayOffline(t *testing.T) {
	isolatedCLI(t)
	if err := config.Save(&config.Config{RememberPalette: true}); err != nil {
		t.Fatal(err)
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(filepath.Dir(path), "palette.json")
	const fixture = `{"pins":["private-unknown"]}`
	if err := os.WriteFile(saved, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, "", 0, "config", "check", "--json")
	if out != "{\"valid\":true}\n" {
		t.Fatal("config check disclosed palette state")
	}
	run(t, "", 0, "connections", "add", "fixture", "--env", "PALETTE_FIXTURE")
	if cfg, err := config.Load(); err != nil || !cfg.RememberPalette {
		t.Fatal("updating a profile lost palette opt-in", err)
	}
	if data, err := os.ReadFile(saved); err != nil || string(data) != fixture {
		t.Fatal("offline command changed palette state", err)
	}
}

func TestSessionSettingsStayOffline(t *testing.T) {
	isolatedCLI(t)
	cfg := &config.Config{Session: config.Session{Enabled: true, Drafts: true, FilterValues: true}}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	session := filepath.Join(filepath.Dir(path), "session.json")
	const expired = `{"version":1,"saved_at":"2000-01-01T00:00:00Z","tabs":[{"draft":"private-draft"}]}`
	if err := os.WriteFile(session, []byte(expired), 0600); err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, "", 0, "config", "check", "--json")
	if out != "{\"valid\":true}\n" {
		t.Fatal("config check disclosed session data")
	}
	run(t, "", 0, "connections", "add", "fixture", "--env", "SESSION_FIXTURE")
	t.Setenv("SESSION_FIXTURE", db.DemoDSN)
	run(t, "", 0, "query", "SELECT 1", "--conn", "fixture", "--json")
	saved, err := config.Load()
	if err != nil || saved.Session != cfg.Session {
		t.Fatal("profile update lost session preferences")
	}
	if data, err := os.ReadFile(session); err != nil || string(data) != expired {
		t.Fatal("non-interactive command touched session data")
	}
}

func TestInvalidRequiredReportMasks(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("MASK_TEST_URL", db.DemoDSN)
	saveReportSQL(t, "orders", "SELECT 'private-value' AS email")
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	const raw = `{"connections":[{"name":"client","env":"MASK_TEST_URL",
		"required_report_masks":{"orders":["private-label"],"orders":["email"]}}]}`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"config", "check"}, {"--conn", "client", "report", "preview", "orders"}} {
		_, msg := run(t, "", 1, append(args, "--json")...)
		if !json.Valid([]byte(msg)) || !strings.Contains(msg, "invalid_profile") || strings.Contains(msg, "private") {
			t.Fatal("unexpected profile error", msg)
		}
	}
}

func TestAgentInitCLI(t *testing.T) {
	isolatedCLI(t)
	doc := readCommandHelp(t, "agent init")
	form := doc.Forms[0]
	if !form.Flags["client"].Required || !form.Flags["output-dir"].Required || form.Flags["dsn"] != nil ||
		!slices.Equal(form.Flags["client"].Enum, []string{"codex", "claude"}) || len(form.ExactlyOne) != 4 {
		t.Fatal("incorrect agent init discovery")
	}
	dir := t.TempDir()
	out, _ := run(t, "", 0, "agent", "init", "--client", "codex", "--output-dir", dir, "--demo", "--format", "table")
	for _, part := range []string{"Preview", "--apply", dir, ".agents/skills/lazydb/SKILL.md", ".codex/config.toml", "query", "[mcp_servers.lazydb]", "To remove"} {
		if !strings.Contains(out, part) {
			t.Fatal("missing agent preview detail", part)
		}
	}
	_, msg := run(t, "", 2, "agent", "init", "--client", "do_not_emit", "--demo", "--output-dir", dir, "--json")
	checkHelpSchema(t, doc.ErrorSchema, msg, true)
	if strings.Contains(msg, "do_not_emit") {
		t.Fatal("leaked invalid client value")
	}
}

func TestMCPRestrictUsage(t *testing.T) {
	isolatedCLI(t)
	audit := filepath.Join(t.TempDir(), "audit")
	t.Setenv("LAZYDB_AUDIT_DIR", audit)
	for _, flags := range [][]string{
		{}, {"--apply"}, {"--dry-run", "--apply"}, {"--dry-run", "--review-id", "do_not_emit"},
		{"--dry-run", "--dry-run"}, {"--dry-run", "--dsn", "do_not_emit"}, {"--demo=false"},
		{"--file", "do_not_emit", "--bad=do_not_emit"}, {"--apply=do_not_emit"},
		{"--dry-run", "--format", "csv"}, {"--dry-run", "--allow-production=false"},
	} {
		_, msg := run(t, "", 2, append([]string{"mcp", "restrict", "North", "--json"}, flags...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "do_not_emit") {
			t.Fatal("unsafe restriction error")
		}
	}
	if _, err := os.Stat(audit); !os.IsNotExist(err) {
		t.Fatal("invalid restriction created audit files")
	}
}

func TestAgentSessionCLI(t *testing.T) {
	isolatedCLI(t)
	run(t, "", 0, "connections", "add", "reader", "--env", "AGENT_DEMO")
	doc := readCommandHelp(t, "agent session")
	flags := doc.Forms[0].Flags
	if !flags["conn"].Required || !flags["task"].Required || !flags["ttl"].Required ||
		!flags["tool"].Repeatable || flags["tool"].Default != "ping" || !slices.Contains(flags["tool"].Enum, "query") ||
		slices.Contains(flags["tool"].Enum, "propose_export") || flags["demo"] != nil || flags["report"] != nil ||
		flags["apply"] == nil || flags["total-calls"].Default != "10" || flags["total-rows"].Default != "100" ||
		flags["total-bytes"].Default != "262144" || *flags["limit"].Maximum != 200 || *flags["max-bytes"].Maximum != 1048576 {
		t.Fatal("incorrect session discovery")
	}
	args := []string{"agent", "session", "--conn", "reader", "--task", "review-42", "--ttl", "2m", "--format", "table"}
	out, _ := run(t, "", 0, args...)
	for _, part := range []string{"Preview", "--apply", "reader", "review-42", "2m", "ping", "5000 ms", "20 rows", "65536 bytes", "10 calls", "100 rows", "262144 bytes"} {
		if !strings.Contains(out, part) {
			t.Fatal("missing session preview detail", part)
		}
	}
	out, _ = run(t, "", 0, append(args, "--tool", "query", "--apply")...)
	for _, part := range []string{"active", "expires", "database role", "lazydb mcp --grant ", "lazydb grants list", "lazydb grants revoke "} {
		if !strings.Contains(out, part) {
			t.Fatal("missing session receipt detail", part)
		}
	}
	_, msg := run(t, "", 2, "agent", "session", "--ttl", "do_not_emit", "--json")
	checkHelpSchema(t, doc.ErrorSchema, msg, true)
	if strings.Contains(msg, "do_not_emit") || !strings.Contains(msg, "agent session") {
		t.Fatal("unsafe or misleading session diagnostic")
	}
}

func TestMCPReceiptLookup(t *testing.T) {
	isolatedCLI(t)
	id := strconv.FormatInt(time.Now().Unix(), 10) + "-07f67c11cfa64ae17af2d8bd681b3f94"
	doc := readCommandHelp(t, "mcp receipt").Forms[0]
	for _, args := range [][]string{{"--help", "--json"}, {"help", "mcp", "--json"}} {
		out, _ := run(t, "", 0, args...)
		if !strings.Contains(out, "request_id") || !strings.Contains(out, "recover_only") || !strings.Contains(out, "mcp receipt") {
			t.Fatal("missing MCP export recovery guide")
		}
	}
	out, _ := run(t, "", 0, "mcp", "receipt", id, "--json")
	checkHelpSchema(t, doc.Result, out, true)
	if !strings.Contains(out, `"status":"unknown"`) || strings.Contains(out, `"receipt"`) {
		t.Fatal(out)
	}
	table, _ := run(t, "", 0, "mcp", "receipt", id, "--format", "table")
	if !strings.Contains(table, "unknown") {
		t.Fatal(table)
	}
	run(t, "", 2, "mcp", "receipt", id, "--format", "csv")
	for _, tail := range [][]string{
		{}, {"../private_value"}, {id, "extra"}, {id, "--demo=false"}, {id, "--conn", "private_value"},
		{id, "--grant", "private_value"}, {id, "--json", "--json"},
		{id, "--json", "--format", "table"}, {id, "--json=private_value"}, {id, "--before-id", "1"},
	} {
		_, msg := run(t, "", 2, append([]string{"mcp", "receipt"}, tail...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private_value") {
			t.Fatal(msg)
		}
	}
	path, _ := config.Path()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "mcp-exports"), []byte("private_value"), 0600); err != nil {
		t.Fatal(err)
	}
	_, msg := run(t, "", 1, "mcp", "receipt", id)
	if !strings.Contains(msg, "operation_failed") || strings.Contains(msg, "private_value") || strings.Contains(msg, filepath.Dir(path)) {
		t.Fatal(msg)
	}
}

func TestMCPReportGuideAndStartup(t *testing.T) {
	isolatedCLI(t)
	guide, _ := run(t, "", 0, "--help", "--json")
	for _, name := range []string{"list_reports", "describe_report", "run_report", "propose_export"} {
		if !strings.Contains(guide, name) {
			t.Fatalf("missing MCP guide for %s", name)
		}
	}
	t.Setenv("MCP_FIXTURE", db.DemoDSN)
	run(t, "", 0, "connections", "add", "reader", "--env", "MCP_FIXTURE")
	path := filepath.Join(t.TempDir(), "private_value.toml")
	const policy = "profile='reader'\nmode='reports-only'\ntools=['list_reports']\nreports=['private_value']"
	if err := os.WriteFile(path, []byte(policy), 0600); err != nil {
		t.Fatal(err)
	}
	if _, msg := run(t, "", 1, "mcp", "--policy", path); !json.Valid([]byte(msg)) || strings.Contains(msg, "private_value") {
		t.Fatal(msg)
	}
	saveReportSQL(t, "private_value", "SELECT 1 AS id")
	if out, _ := run(t, "", 0, "mcp", "--policy", path); out != "" {
		t.Fatal("unexpected protocol output")
	}
}

func TestSQLExportGrantFlags(t *testing.T) {
	isolatedCLI(t)
	run(t, "", 0, "connections", "add", "reader", "--env", "SQL_EXPORT_DEMO")
	run(t, "", 0, "connections", "add", "prod", "--env", "SQL_EXPORT_DEMO", "--production")
	dir := grantOutputDir(t)
	base := []string{"grants", "create", "--conn", "reader", "--task", "review", "--ttl", "10m"}
	output := []string{"--output-dir", dir, "--output-format", "csv", "--mask", "private_label"}
	proposal := []string{"--tool", "propose_export", "--allow-sql"}
	reject := func(code int, args []string) {
		t.Helper()
		_, msg := run(t, "", code, args...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private_") {
			t.Fatal("unsafe export grant error")
		}
	}
	for _, scope := range [][]string{
		{"--tool", "propose_export"}, {"--allow-sql"}, {"--tool", "propose_export", "--allow-sql=false"},
		{"--tool", "query"}, {"--tool", "query", "--allow-sql"}, {"--report", "orders", "--allow-sql"},
		{"--tool", "propose_export", "--allow-sql=private_value"},
	} {
		reject(2, slices.Concat(base, scope, output))
	}
	for i := 0; i < len(output); i += 2 {
		reject(2, slices.Concat(base, proposal, output[:i], output[i+2:]))
	}
	for _, extra := range [][]string{
		{"--allow-sql"}, {"--report", "orders"}, {"--tool", "query"}, {"--tool", "propose_export"},
		{"--output-format", "csv"}, {"--output-format", "pdf"}, {"--mask", ""}, {"--limit", "0"},
		{"--max-bytes", "268435457"}, {"--timeout", "0s"}, {"--dsn", "private_value"},
	} {
		reject(2, slices.Concat(base, proposal, output, extra))
	}
	base[3] = "prod"
	reject(1, slices.Concat(base, proposal, output))
	if out, _ := run(t, "", 0, "grants", "list"); out != "{\"grants\":[]}\n" {
		t.Fatal("invalid export scope persisted")
	}
	form := readCommandHelp(t, "grants create").Forms[0]
	if !slices.Contains(form.Flags["tool"].Enum, "propose_export") || form.Flags["allow-sql"] == nil ||
		!slices.Equal(form.Flags["allow-sql"].Requires, []string{"tool", "output-dir", "output-format", "mask"}) {
		t.Fatal("missing export requirements")
	}
}

func TestMCPExpiredPolicy(t *testing.T) {
	isolatedCLI(t)
	path := filepath.Join(t.TempDir(), "private_value.toml")
	// Expiry takes precedence even when the named profile doesn't exist.
	const policy = "profile='private_value'\nmode='catalog'\ntools=['ping']\nexpires_at='2000-01-01T00:00:00Z'"
	if err := os.WriteFile(path, []byte(policy), 0600); err != nil {
		t.Fatal(err)
	}
	_, msg := run(t, "", 2, "mcp", "--policy", path)
	if !json.Valid([]byte(msg)) || strings.Contains(msg, "private_value") || !strings.Contains(msg, `"code":"permission_denied"`) {
		t.Fatal(msg)
	}
}

func TestMCPPolicyProfile(t *testing.T) {
	isolatedCLI(t)
	if out, _ := run(t, "", 0, "help", "mcp", "--json"); !strings.Contains(out, "context_ttl_seconds") {
		t.Fatal("missing opt-in context snapshot guidance")
	}
	path := filepath.Join(t.TempDir(), "private_value.toml")
	const policy = "profile='private_value'\nmode='catalog'\ntools=['ping']"
	if err := os.WriteFile(path, []byte(policy), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	for _, args := range [][]string{
		{"mcp", "--policy", path}, {"mcp", "--policy", path, "--policy", path},
		{"mcp", "--policy", path, "--conn", "private_value"}, {"mcp", "--policy", path, "--demo"},
		{"mcp", "--policy", path, "--sqlite", "private_value"}, {"mcp", "--policy", path, "--dsn", "private_value"},
		{"mcp", "--policy", path, "--timeout", "private_value"}, {"mcp", "--policy", ""},
		{"mcp", "--policy", path + ".missing"}, {"query", "--policy", path, "SELECT private_value"},
	} {
		_, msg := run(t, "", 2, args...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private_value") {
			t.Fatal(msg)
		}
	}
	t.Setenv("LAZYDB_DSN", "invalid")
	t.Setenv("PRIVATE_VALUE_ENV", "")
	run(t, "", 0, "connections", "add", "private_value", "--env", "PRIVATE_VALUE_ENV")
	if _, msg := run(t, "", 2, "mcp", "--policy", path); strings.Contains(strings.ToLower(msg), "private_value") {
		t.Fatal(msg)
	}
	t.Setenv("PRIVATE_VALUE_ENV", db.DemoDSN)
	if out, _ := run(t, "", 0, "mcp", "--policy", path); out != "" {
		t.Fatal("unexpected protocol output")
	}
	for _, args := range [][]string{{"--help"}, {"--help", "--json"}, {"completion", "bash"}, {"completion", "zsh"}, {"completion", "fish"}} {
		out, _ := run(t, "", 0, args...)
		if !strings.Contains(out, "policy") {
			t.Fatal("policy missing from guide or completion")
		}
	}
}

func TestAgentEntrypoints(t *testing.T) {
	t.Setenv("LAZYDB_DSN", "")
	out, _ := run(t, "", 0, "context", "main", "--demo", "--limit", "1")
	var view struct {
		Tables    []struct{ Table string }
		Total     int `json:"total_tables"`
		Truncated bool
	}
	if err := json.Unmarshal([]byte(out), &view); err != nil || len(view.Tables) != 1 || view.Total != 3 || !view.Truncated || strings.Contains(out, "Marina") {
		t.Fatal(out, err)
	}
	if strings.Contains(out, `"version"`) || strings.Contains(out, `"state"`) {
		t.Fatal("ordinary context opted into snapshots", out)
	}
	_, invalid := run(t, "", 2, "--demo", "context", "--since", "-", "--json")
	if !strings.Contains(invalid, "invalid_input") || !strings.Contains(invalid, "--since") {
		t.Fatal(invalid)
	}
	out, _ = run(t, "", 0, "--demo", "context", "--table", "orders", "--budget", "800", "--format", "markdown")
	if len(out) > 800 || !strings.Contains(out, "→") || !strings.Contains(out, "customers") || strings.Contains(out, "Marina") {
		t.Fatal(out)
	}
	_, stderr := run(t, "", 1, "--demo", "context", "--table", "orders", "--budget", "1", "--format", "markdown")
	if !strings.Contains(stderr, "increase the budget") {
		t.Fatal(stderr)
	}
	out, _ = run(t, "", 0, "join", "orders", "customers", "--demo", "--json")
	var joins struct{ Paths []struct{ SQL string } }
	if err := json.Unmarshal([]byte(out), &joins); err != nil || len(joins.Paths) != 1 {
		t.Fatal(out, err)
	}
	out, _ = run(t, joins.Paths[0].SQL, 0, "--demo", "query", "--limit", "1")
	if !strings.Contains(out, `"row_count":1`) || !strings.Contains(out, `"truncated":true`) {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, "--demo", "join", "main", "orders", "customers", "--format", "table")
	if !strings.Contains(out, `JOIN "main"."customers"`) {
		t.Fatal(out)
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		out, _ := run(t, "", 0, "completion", shell)
		if !strings.Contains(out, "lazydb") || !strings.Contains(out, "--") || json.Valid([]byte(out)) {
			t.Fatalf("invalid completion for %s", shell)
		}
	}
	if out, _ := run(t, "", 0, "mcp", "--demo"); out != "" {
		t.Fatal("unexpected protocol output")
	}
	_, msg := run(t, "", 1, "mcp", "--dsn", "postgres://fake:do_not_emit@invalid:badport/db")
	if strings.Contains(msg, "do_not_emit") || !strings.Contains(msg, "cannot open MCP database target") {
		t.Fatal(msg)
	}
	for _, args := range [][]string{{"mcp"}, {"--demo", "mcp", "--json"}, {"--demo", "completion", "bash"}, {"completion", "elvish"}, {"completion", "fish", "--json"}, {"join", "orders"}, {"context", "foo", "bar"}, {"context", "--limit", "0"}, {"join", "orders", "customers", "--limit", "1"}, {"query", "--demo", "--production", "SELECT 1"}} {
		run(t, "", 2, args...)
	}
}

func TestAuditStorageWarning(t *testing.T) {
	isolatedCLI(t)
	for _, flag := range []string{"--help", "--help --json"} {
		out, _ := run(t, "", 0, strings.Fields(flag)...)
		if !strings.Contains(out, "LAZYDB_AUDIT_DIR") {
			t.Fatal("audit opt-in missing from guide")
		}
	}
	const sql = "SELECT 1"
	want, _ := run(t, "", 0, "--demo", "query", sql)
	// A non-directory is deterministic even when running as root.
	path := filepath.Join(t.TempDir(), "private_path")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAZYDB_AUDIT_DIR", path)
	var out, stderr bytes.Buffer
	code := Run(t.Context(), "test", []string{"--demo", "query", sql}, nil, &out, &stderr)
	if code != 0 || out.String() != want || !json.Valid(stderr.Bytes()) ||
		!strings.Contains(stderr.String(), "audit log") || strings.Contains(stderr.String(), "private_path") {
		t.Fatalf("unexpected output %d %q %q", code, out.String(), stderr.String())
	}
}

func TestProductionProfileFlag(t *testing.T) {
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(name, t.TempDir())
	}
	t.Setenv("LAZYDB_FIXTURE_URL", db.DemoDSN)
	run(t, "", 0, "connections", "add", "customer-db", "--production", "--env", "LAZYDB_FIXTURE_URL")
	cfg, err := config.Load()
	if err != nil || len(cfg.Connections) != 1 || !cfg.Connections[0].Production {
		t.Fatalf("missing production flag: %v", err)
	}
	run(t, "", 1, "--conn", "customer-db", "query", "DELETE FROM orders")
	cfg.Keybindings = map[string]string{"sort": "f"}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	_, msg := run(t, "", 2, "config", "check", "--json")
	if !strings.Contains(msg, "conflicts") {
		t.Fatal(msg)
	}
}

func writeLayout(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "layout.json")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDashboardReceiptAndPage(t *testing.T) {
	isolatedCLI(t)
	saveReportSQL(t, "count", `SELECT COUNT(*) AS orders FROM orders WHERE id >= {{min:int}}`)
	saveReportSQL(t, "daily", `SELECT id, {{label:text}} AS city, total FROM orders WHERE id >= {{min:int}} AND id >= {{min:int}} ORDER BY id`)
	saveReportSQL(t, "empty", `SELECT id FROM orders WHERE 0`)
	layout := writeLayout(t, `{"title":"R&D <orders>","sections":[
		{"name":"注文","report":"count","limit":1,"metric":true},
		{"name":"<script>","report":"daily","mask":["CITY"],"limit":2,"chart":{"kind":"bar","x":"id","y":"total","unit":"USD"}},
		{"name":"Other","report":"empty","limit":3}
	]}`)
	html := filepath.Join(t.TempDir(), "orders.html")
	args := []string{"dashboard", "--demo", "-f", layout, "--html", html, "--param", "label=private=x", "--param", "min=1", "--json"}
	out, _ := run(t, "", 0, args...)
	var receipt struct {
		Files    []string
		Complete bool
		Sections []struct {
			Name, Report        string
			RowCount            int `json:"row_count"`
			Complete, Truncated bool
		}
	}
	if json.Unmarshal([]byte(out), &receipt) != nil || receipt.Complete || !strings.Contains(out, `"shared_snapshot":false`) ||
		!slices.Equal(receipt.Files, []string{html}) || len(receipt.Sections) != 3 || strings.Contains(out, "private=x") {
		t.Fatal(out)
	}
	if a, b, c := receipt.Sections[0], receipt.Sections[1], receipt.Sections[2]; a.Name != "注文" || !a.Complete || a.RowCount != 1 || b.Report != "daily" || b.Complete || !b.Truncated || b.RowCount != 2 || !c.Complete || c.RowCount != 0 {
		t.Fatal(out)
	}
	data, err := os.ReadFile(html)
	page := string(data)
	if err != nil || strings.Count(page, "<table ") != 3 || strings.Count(page, "[REDACTED]") != 2 || strings.Count(page, "<rect") != 2 {
		t.Fatal("unexpected dashboard", err)
	}
	for _, want := range []string{"R&amp;D &lt;orders&gt;", "&lt;script&gt;", "注文", `href="#section-2"`, `aria-labelledby="section-2" aria-describedby="section-2-count"`, `tabindex="0"`, `scope="col"`, "Truncated", "0 rows", "total (USD)", "separate read-only queries", "default-src 'none'", "@media print", "Back to sections"} {
		if !strings.Contains(page, want) {
			t.Fatal("missing", want)
		}
	}
	for _, bad := range []string{"private", "<script", "https://", "SELECT ", "{{min:int}}"} {
		if strings.Contains(page, bad) {
			t.Fatal("unexpected page data", bad)
		}
	}
	_, msg := run(t, "", 1, args...)
	if !strings.Contains(msg, "already exists") {
		t.Fatal(msg)
	}
	unchanged, err := os.ReadFile(html)
	if err != nil || !bytes.Equal(unchanged, data) {
		t.Fatal("overwrote existing file", err)
	}
	out, _ = run(t, "", 0, "--help", "--json")
	if !strings.Contains(out, `"dashboard":`) || !strings.Contains(out, `"explicit_target":true`) {
		t.Fatal("missing dashboard guide")
	}
}

func TestDashboardRepeatedReportMasks(t *testing.T) {
	isolatedCLI(t)
	saveReportSQL(t, "regions", "SELECT 'North' AS region, 3 AS orders")
	layout := writeLayout(t, `{"title":"Results","sections":[
		{"name":"Regions","report":"regions","limit":1,"mask":["orders"]},
		{"name":"Counts","report":"regions","limit":1,"mask":["region"]}
	]}`)
	html := filepath.Join(t.TempDir(), "result.html")
	out, _ := run(t, "", 0, "dashboard", "--demo", "-f", layout, "--html", html, "--format", "table")
	if strings.Count(out, "1 row · complete") != 2 || strings.Contains(out, "North") {
		t.Fatal(out)
	}
	raw, err := os.ReadFile(html)
	if err != nil || bytes.Count(raw, []byte("North")) != 1 || bytes.Count(raw, []byte(">3</td>")) != 1 || bytes.Count(raw, []byte("[REDACTED]")) != 2 {
		t.Fatal("section masks were not independent", err)
	}
}

func TestDashboardPreflight(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	saveReportSQL(t, "orders", "SELECT {{at:int}}")
	saveReportSQL(t, "conflict", "SELECT {{at:text}}")
	dest := filepath.Join(t.TempDir(), "never.html")
	valid := `{"title":"One","sections":[{"name":"A","report":"orders","limit":1}]}`
	base := []string{"dashboard", "--json", "-f", writeLayout(t, valid), "--html", dest}
	for _, extra := range [][]string{
		{"--param", "at=1"}, {"--demo", "--sqlite", "private"}, {"--demo", "--param", "at=1", "--limit", "2"},
		{"--demo", "--mask", "a"}, {"--demo", "--param", "at=1", "--csv", "private"}, {"--demo", "--param", "at=1", "--html", "private"},
		{"--demo", "--param", "at=1", "--timeout=private"}, {"--demo", "--param", "at=1", "--unknown=private"},
		{"--demo", "extra"}, {"--demo", "--param", "at=1", "--chart", "auto"},
	} {
		_, msg := run(t, "", 2, append(slices.Clone(base), extra...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	for _, params := range [][]string{nil, {"--param", "at=private"}, {"--param", "at=1", "--param", "at=2"}, {"--param", "at=1", "--param", "other=private"}} {
		_, msg := run(t, "", 2, append(append(slices.Clone(base), "--conn", "private"), params...)...)
		if !strings.Contains(msg, "param") || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	for _, bad := range []string{
		valid + valid, strings.Repeat(" ", 65537), strings.Replace(valid, `"limit":1`, `"limit":501`, 1), strings.Replace(valid, `,"limit":1`, "", 1),
		strings.Replace(valid, `"limit":1`, `"limit":1,"mask":["a"],"mask":[]`, 1),
		strings.Replace(valid, `"limit":1`, `"limit":1,"Mask":["a"]`, 1),
		strings.Replace(valid, `"limit":1`, `"limit":1,"sql":"private"`, 1),
		strings.Replace(valid, `"orders"`, `"../private"`, 1),
		strings.Replace(valid, `"orders"`, `"unknown"`, 1),
		`{"title":"bad","sections":[{"name":"A","report":"orders","limit":1},{"name":"B","report":"conflict","limit":1}]}`,
		`{"title":"bad","sections":[{"name":"A","report":"orders","limit":1},{"name":"A","report":"orders","limit":1}]}`,
	} {
		_, msg := run(t, "", 2, "--demo", "dashboard", "--json", "--param", "at=1", "-f", writeLayout(t, bad), "--html", dest)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("created output on usage error")
	}
}

func TestDashboardDiscardsFailedSections(t *testing.T) {
	isolatedCLI(t)
	saveReportSQL(t, "ok", "SELECT 1 AS n")
	saveReportSQL(t, "bad", "SELECT private FROM private_table")
	saveReportSQL(t, "write", "DELETE FROM orders")
	saveReportSQL(t, "many", "SELECT id FROM orders")
	saveReportSQL(t, "data", "SELECT 'private' AS city, 8 AS n")
	dir := t.TempDir()
	for _, section := range []string{
		`"report":"bad"`, `"report":"write"`, `"report":"many","metric":true`,
		`"report":"ok","mask":["unknown"]`, `"report":"data","mask":["n"],"chart":{"kind":"line","x":"city","y":"n"}`,
	} {
		layout := writeLayout(t, `{"title":"Page","sections":[{"name":"A","report":"ok","limit":1},{"name":"B","limit":1,`+section+`}]}`)
		_, msg := run(t, "", 1, "--demo", "dashboard", "--json", "-f", layout, "--html", filepath.Join(dir, "page.html"))
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") || !strings.Contains(msg, "section 2") {
			t.Fatal(msg)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatal("failed dashboard retained output", err)
		}
	}
}

func TestContractCLI(t *testing.T) {
	isolatedCLI(t)
	path := saveContract(t, idContract)
	const input = `[{"id":1},{"id":"private-cell"}]`
	_, msg := run(t, input, 1, "render", "--contract", path, "--json")
	checkContractFailure(t, "render", msg, "type", 1, 2)
	_, msg = run(t, input, 1, "render", "--contract", path, "--format", "table")
	if !strings.Contains(msg, "row 2, column 1") || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
	out, _ := run(t, input, 0, "render", "--contract", path, "--limit", "1", "--json")
	if !strings.Contains(out, `"rows":[["1"]]`) || !strings.Contains(out, `"truncated":true`) {
		t.Fatal(out)
	}
}

func TestContractRuleCLI(t *testing.T) {
	isolatedCLI(t)
	out, _ := run(t, "", 0, "--help", "--json")
	var help struct {
		Contract struct {
			V2 struct {
				Example json.RawMessage
			} `json:"version_2"`
		}
	}
	if err := json.Unmarshal([]byte(out), &help); err != nil || help.Contract.V2.Example == nil {
		t.Fatal("missing version 2 contract example", err)
	}
	path := saveContract(t, string(help.Contract.V2.Example))
	const input = `[{"id":"01","status":"paid","paid":1000,"total":1e3}]`
	out, _ = run(t, input, 0, "render", "--contract", path, "--json")
	if !strings.Contains(out, `"rows":[["01","paid","1000","1e3"]]`) {
		t.Fatal("validation rewrote values", out)
	}
	for _, tc := range []struct {
		from, to, rule string
		col            int
	}{
		{`"paid"`, `"private-value"`, "allowed", 2},
		{"1e3", "1000.00000000000000001", "range", 4},
		{"1000", "1000.00000000000000001", "comparison", 3},
		{"01", strings.Repeat("9", 65537), "number_limit", 1},
	} {
		_, msg := run(t, strings.Replace(input, tc.from, tc.to, 1), 1, "render", "--contract", path, "--json")
		checkContractFailure(t, "render", msg, tc.rule, tc.col, 1)
	}
}

func TestRenderOffline(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", "invalid://must-not-connect")
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("invalid config"), 0600); err != nil {
		t.Fatal(err)
	}
	result, _ := run(t, "", 0, "--demo", "query", "SELECT 42 AS n, NULL AS n, '' AS e, 'NULL' AS v FROM orders", "--limit", "2", "--json")
	out, _ := run(t, result, 0, "render", "--json")
	if out != result {
		t.Fatal(out, result)
	}
	out, _ = run(t, `[{"city":"São Paulo","id":1},{"id":2,"city":"Belém"}]`, 0, "render", "--format", "table", "--limit", "1")
	if !strings.Contains(out, "São Paulo") || !strings.Contains(out, "truncated") || strings.Contains(out, "Belém") || strings.Contains(out, "0s") {
		t.Fatal(out)
	}
	out, _ = run(t, `[{"name":"a\u001b[31m\nn"}]`, 0, "render", "--format", "table")
	if strings.Contains(out, "\x1b") || !strings.Contains(out, "␛[31m↵n") {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, "--help", "--json")
	if !strings.Contains(out, `"offline":true`) || !strings.Contains(out, `"name":"render"`) {
		t.Fatal(out)
	}
}

func TestChartOutputs(t *testing.T) {
	isolatedCLI(t)
	input := `{"columns":["day","cost","memo"],"rows":[["西",-2.50,"private-memo"],["<script>",null,"private-memo"]],"truncated":true}`
	args := []string{"render", "--chart", "line", "--x", "day", "--y", "cost", "--unit", "USD", "--mask", "memo"}
	out, _ := run(t, input, 0, args...)
	for _, want := range []string{"cost (USD) by day", "西", "-2.50", "missing", "truncated"} {
		if !strings.Contains(out, want) {
			t.Fatal(out)
		}
	}
	html := filepath.Join(t.TempDir(), "chart.html")
	out, _ = run(t, input, 0, append(args, "--html", html, "--json")...)
	if !strings.Contains(out, `"truncated":true`) || strings.Contains(out, "private-memo") {
		t.Fatal(out)
	}
	raw, err := os.ReadFile(html)
	page := string(raw)
	if err != nil || strings.Contains(page, "private") || strings.Contains(page, "<script") {
		t.Fatal("unsafe chart", err)
	}
	for _, want := range []string{"<svg", "<circle", "<table", `scope="col"`, "&lt;script&gt;", "[REDACTED]", "SQL NULL", "Truncated", "@media print", "default-src 'none'"} {
		if !strings.Contains(page, want) {
			t.Fatal("missing", want)
		}
	}
	out, _ = run(t, `[{"label":"private","count":12}]`, 0, "render", "--chart", "bar", "--x", "label", "--y", "count", "--mask", "label")
	if strings.Contains(out, "private") || !strings.Contains(out, "[REDACTED]") {
		t.Fatal(out)
	}
	for _, data := range []string{`[{"label":"a","count":"12"}]`, `[{"label":1,"count":12}]`, `[{"label":"a","count":null}]`, `[{"label":"a","count":1},{"label":"b","count":"2"}]`} {
		out, _ = run(t, data, 0, "render", "--chart", "auto")
		if !strings.Contains(out, "Chart skipped") || !strings.Contains(out, "count") {
			t.Fatal(out)
		}
	}
	out, _ = run(t, `[{"label":"a","count":12}]`, 0, "render", "--chart", "auto", "--mask", "count")
	if !strings.Contains(out, "Chart skipped") || strings.Contains(out, "12") {
		t.Fatal(out)
	}
}

func TestChartReportLimits(t *testing.T) {
	isolatedCLI(t)
	sql := "WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n < 310) SELECT n AS day, -n AS cost FROM seq ORDER BY n"
	args := []string{"--demo", "report", "--chart", "bar", "--x", "day", "--y", "cost"}
	out, _ := run(t, sql, 0, args...)
	if !strings.Contains(out, "200 rows shown · truncated") || strings.Contains(out, "-201") {
		t.Fatal("unbounded report")
	}
	saveReportSQL(t, "daily", sql)
	dir := t.TempDir()
	html, csv := filepath.Join(dir, "daily.html"), filepath.Join(dir, "daily.csv")
	files := []string{"--html", html, "--csv", csv, "--json"}
	_, msg := run(t, sql, 1, append(append(slices.Clone(args), files...), "--mask", "cost")...)
	if strings.Contains(msg, "-1") {
		t.Fatal(msg)
	}
	for _, path := range []string{html, csv} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("partial file", path)
		}
	}
	out, _ = run(t, "", 0, append(append(slices.Clone(args), files...), "run", "daily", "--limit", "300")...)
	raw, err := os.ReadFile(html)
	if err != nil || strings.Count(string(raw), "<rect") != 300 || !strings.Contains(out, `"row_count":300,"truncated":true`) {
		t.Fatal(out, err)
	}
	raw, err = os.ReadFile(csv)
	if err != nil || bytes.Count(raw, []byte("\n")) != 301 {
		t.Fatal("file row sets differ", err)
	}
	out, _ = run(t, "SELECT 1 AS day, 0 AS cost WHERE 0", 0, args...)
	if !strings.Contains(out, "No rows") || !strings.Contains(out, "0 rows") {
		t.Fatal(out)
	}
}

func TestChartRejectsInvalidRequests(t *testing.T) {
	for _, args := range [][]string{
		{"render", "--chart", "bar"}, {"render", "--unit", "USD"}, {"render", "--chart", "pie"},
		{"render", "--chart", "auto", "--interactive"}, {"render", "--chart", "auto", "--limit", "501"},
		{"render", "--chart", "auto", "--json"}, {"render", "--chart", "auto", "--csv", "unused.csv"},
		{"query", "--chart", "auto"}, {"report", "list", "--chart", "auto"},
	} {
		run(t, "", 2, args...)
	}
	for _, data := range []string{`{"columns":["x","x","y"],"rows":[]}`, `[{"x":"A","y":"private"}]`, `[{"x":"A","Y":10}]`} {
		_, msg := run(t, data, 1, "render", "--chart", "bar", "--x", "x", "--y", "y")
		if strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
}

func TestStatsOfflineOutput(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", "invalid://must-not-connect")
	const input = `{"columns":["secret","amount"," SECRET ","id"],"rows":[["private",12.5,42,9007199254740993],[null,"-3.25","other",3]],"truncated":true}`
	out, _ := run(t, input, 0, "stats", "--column", "id", "--column", "secret", "--column", "amount", "--mask", "SECRET", "--metrics", "sum,mean", "--limit", "2", "--json")
	if strings.TrimSpace(out) != `{"row_count":2,"truncated":true,"columns":[{"name":"id","metrics":{"mean":"4503599627370498","sum":"9007199254740996"}},{"name":"amount","metrics":{"mean":"4.625","sum":"9.25"}}]}` {
		t.Fatal(out)
	}
	out, _ = run(t, input, 0, "stats", "--format", "table", "--mask", "secret,id", "--metrics", "distribution,null_count,sum")
	if strings.Contains(strings.ToLower(out), "secret") || strings.Contains(out, "private") || !strings.Contains(out, "9.25") ||
		!strings.Contains(out, `"-3.25"`) || !strings.Contains(out, "2 rows · truncated") {
		t.Fatal(out)
	}
	_, msg := run(t, "{\"x\":1}\n{\"private\":2}", 2, "stats", "--input", "jsonl", "--limit", "1", "--json")
	if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
}

func TestRenderFiles(t *testing.T) {
	dir := t.TempDir()
	input, html, csv := filepath.Join(dir, "input.json"), filepath.Join(dir, "r.html"), filepath.Join(dir, "r.csv")
	if err := os.WriteFile(input, []byte(`{"rows":[[null,"","<city>"]],"columns":["a","a","b"],"truncated":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, "", 0, "render", "-f", input, "--csv", csv, "--html", html, "--title", "A & B", "--json")
	if !strings.Contains(out, `"truncated":true`) || !strings.Contains(out, `"row_count":1`) || strings.Contains(out, "city") {
		t.Fatal(out)
	}
	h, err := os.ReadFile(html)
	if err != nil || !bytes.Contains(h, []byte("Truncated.")) || !bytes.Contains(h, []byte("A &amp; B")) || !bytes.Contains(h, []byte("&lt;city&gt;")) {
		t.Fatal(err, string(h))
	}
	c, err := os.ReadFile(csv)
	if err != nil || string(c) != "\"a\",\"a\",\"b\"\n\\N,\"\",\"<city>\"\n" {
		t.Fatal(err, string(c))
	}
	run(t, "", 1, "render", "--file", input, "--csv", csv, "--json")
	out, _ = run(t, "col,n\n\"a,b\",007\n", 0, "render", "--input", "csv", "--json")
	if !strings.Contains(out, `"rows":[["a,b","007"]]`) {
		t.Fatal(out)
	}
	out, _ = run(t, `{"columns":["name"],"rows":[]}`, 0, "render", "--json")
	if !strings.Contains(out, `"rows":[]`) {
		t.Fatal(out)
	}
}

func TestReportThemeCLI(t *testing.T) {
	isolatedCLI(t)
	const sql = "SELECT 'private-client' AS client, NULL AS total"
	saveReportSQL(t, "sales", sql)
	theme := filepath.Join("..", "..", "docs", "report-themes", "harbor.json")
	for _, tc := range []struct {
		name, input, title string
		args               []string
	}{
		{"report", sql, "Order totals by city", []string{"--demo", "report"}},
		{"saved", "", "Order totals by city", []string{"--demo", "report", "run", "sales"}},
		{"render", `[{"client":"private-client","total":null}]`, "A &amp; &lt;B&gt;", []string{"render", "--title", "A & <B>"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			html, csv := filepath.Join(dir, "out.html"), filepath.Join(dir, "out.csv")
			args := append(tc.args, "--report-theme", theme, "--html", html, "--csv", csv, "--mask", "client", "--json")
			out, _ := run(t, tc.input, 0, args...)
			if !strings.Contains(out, `"row_count":1,"truncated":false`) || strings.Contains(out, "harbor") || strings.Contains(out, "private-client") {
				t.Fatal(out)
			}
			data, err := os.ReadFile(html)
			if err != nil {
				t.Fatal(err)
			}
			page := string(data)
			for _, want := range []string{"Harbor &amp; Field", "<title>" + tc.title + "</title>", "--primary: #173653", "--accent: #ed7849",
				"img-src data:", `src="data:image/png;base64,iVBOR`, "Internal use only", "[REDACTED]", "SQL NULL"} {
				if !strings.Contains(page, want) {
					t.Errorf("missing %q", want)
				}
			}
			for _, unwanted := range []string{"private", "harbor.png", "harbor.json", "SELECT ", db.DemoDSN, "<script", "https://", "http://"} {
				if strings.Contains(page, unwanted) {
					t.Errorf("unexpected %q", unwanted)
				}
			}
			if data, err := os.ReadFile(csv); err != nil || string(data) != "\"client\",\"total\"\n\"[REDACTED]\",\\N\n" {
				t.Fatal("theme changed CSV", err)
			}
		})
	}
	out, _ := run(t, "", 0, "--help", "--json")
	if !strings.Contains(out, `"report-theme"`) || !strings.Contains(out, `"report_theme"`) || !strings.Contains(out, `"max_logo_bytes"`) {
		t.Fatal("missing report theme discovery")
	}
}

func TestRenderClientThemePreview(t *testing.T) {
	clientThemes(t)
	run(t, "", 0, "config", "check", "--json")
	t.Setenv("MASK_TEST_URL", "")
	t.Setenv("LAZYDB_DSN", "invalid")
	dir := t.TempDir()
	path := filepath.Join(dir, "preview.html")
	input := `[{"placed":"2026-12-05","total":"12345.6","email":"private-email"}]`
	for _, args := range [][]string{
		{"--client", "acme"}, {"--client", "missing", "--html", path},
		{"--client=", "--html", path}, {"--client", "beta", "--html", path, "--conn", "reader"},
	} {
		_, msg := run(t, input, 2, append([]string{"render", "--json"}, args...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	out, _ := run(t, input, 0, "render", "--client", "acme", "--html", path, "--mask", "email", "--json")
	checkHelpSchema(t, readCommandHelp(t, "render").Forms[0].Result, out, true)
	page := themeOutput(t, path)
	if strings.Contains(out+page, "private-email") || strings.Contains(out, "BRL") ||
		!strings.Contains(page, "Mar &amp; Sol") || !strings.Contains(page, "R$ 12.345,60") || !strings.Contains(page, "[REDACTED]") {
		t.Fatal("incorrect offline preview", out)
	}
}

func TestReportThemeValidationBeforeInput(t *testing.T) {
	isolatedCLI(t)
	dir := t.TempDir()
	theme := filepath.Join(dir, "theme.json")
	if err := os.WriteFile(theme, []byte(`{"version":1,"footer":"<script>private</script>"}`), 0600); err != nil {
		t.Fatal(err)
	}
	html, csv := filepath.Join(dir, "out.html"), filepath.Join(dir, "out.csv")
	for _, args := range [][]string{
		{"render", "--html", html, "--report-theme", ""},
		{"render", "--html", html, "--report-theme", "-"},
		{"render", "--csv", csv, "--report-theme", theme},
		{"query", "SELECT 1", "--report-theme", theme},
		{"render", "--csv", csv, "--html", html, "--report-theme", theme},
		{"--conn", "missing", "report", "--html", html, "--report-theme", theme},
	} {
		_, msg := run(t, "private invalid input", 2, append(args, "--json")...)
		if !json.Valid([]byte(msg)) || !strings.Contains(msg, "theme") || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("invalid theme left output", err)
	}
}

func TestPDFReceiptsAndValidation(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", "invalid://must-not-connect")
	dir := t.TempDir()
	pdf, csv, html := filepath.Join(dir, "r.pdf"), filepath.Join(dir, "r.csv"), filepath.Join(dir, "r.html")
	for _, args := range [][]string{
		{"query", "--demo", "SELECT 1", "--pdf", pdf},
		{"report", "--demo", "SELECT 1", "--pdf", "-", "--csv", csv},
		{"render", "--pdf", ""}, {"render", "--pdf", pdf, "--html", pdf},
		{"render", "--pdf", pdf, "--interactive"},
	} {
		_, msg := run(t, "", 2, args...)
		if !json.Valid([]byte(msg)) {
			t.Fatalf("unexpected diagnostic for %v: %s", args, msg)
		}
	}
	_, msg := run(t, `[{"v":"private`+strings.Repeat("x", 65536)+`"}]`, 1, "render", "--pdf", pdf, "--csv", csv, "--json")
	if !json.Valid([]byte(msg)) || !strings.Contains(msg, "PDF row 1, column 1") || strings.Contains(msg, "private") {
		t.Fatalf("expected cell location only: %.100s", msg)
	}
	out, _ := run(t, `[{"v":"private-cell"},{"v":null}]`, 0, "render", "--pdf", pdf, "--title", "Demo", "--mask", "v", "--limit", "1", "--json")
	var receipt struct {
		Files     []string
		RowCount  int `json:"row_count"`
		Truncated bool
	}
	if json.Unmarshal([]byte(out), &receipt) != nil || receipt.RowCount != 1 || !receipt.Truncated ||
		!slices.Equal(receipt.Files, []string{pdf}) || strings.Contains(out, "private-cell") {
		t.Fatal(out)
	}
	if data, err := os.ReadFile(pdf); err != nil || !bytes.HasPrefix(data, []byte("%PDF-")) {
		t.Fatal("missing PDF", err)
	}
	pdf = filepath.Join(dir, "orders.pdf")
	out, _ = run(t, "SELECT id FROM orders ORDER BY id", 0, "--demo", "report", "--html", html, "--pdf", pdf, "--csv", csv, "--title", "Orders", "--limit", "2", "--format", "table")
	if out != "2 rows · truncated by --limit\n"+csv+"\n"+pdf+"\n"+html+"\n" {
		t.Fatal(out)
	}
}

func TestWorkbookReceipts(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", "invalid://must-not-connect")
	dir := t.TempDir()
	plan, path := filepath.Join(dir, "plan.toml"), filepath.Join(dir, "out.xlsx")
	for name, content := range map[string]string{
		"plan.toml": `[[sheets]]
name = "Sales"
file = "sales.json"
types = { amount = "number" }

[[sheets]]
name = "Adjustments"
file = "returns.csv"
input = "csv"`,
		"sales.json":  `{"columns":["amount","email"],"rows":[[2.5,"private-email"]],"truncated":true}`,
		"returns.csv": "id,email\n0001,private-email\n0002,private-email\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"workbook", "-f", plan, "--mask", "EMAIL", "--xlsx", path}
	out, _ := run(t, "", 0, args...)
	var got export.WorkbookSummary
	want := []export.SheetSummary{{Name: "Sales", RowCount: 1, Truncated: true}, {Name: "Adjustments", RowCount: 2}}
	if json.Unmarshal([]byte(out), &got) != nil || got.RowCount != 3 || !got.Truncated ||
		!slices.Equal(got.Files, []string{path}) || !slices.Equal(got.Sheets, want) || strings.Contains(out, "private-email") || strings.Contains(out, `"metadata"`) {
		t.Fatal(out)
	}
	run(t, "", 1, append(args, "--json")...) // protect existing files
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	out, _ = run(t, "", 0, append(args, "--format", "table")...)
	if !strings.Contains(out, "Sales · 1 row · truncated\nAdjustments · 2 rows\n3 rows · truncated") || strings.Contains(out, "private-email") {
		t.Fatal(out)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "returns.csv"), []byte("id,other\n0002,private\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, msg := run(t, "", 1, append(args, "--json")...)
	if !json.Valid([]byte(msg)) || !strings.Contains(msg, "sheet 2: mask entry") || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("left a partial workbook")
	}
}

func TestRenderRejectsInvalidInput(t *testing.T) {
	newFile := filepath.Join(t.TempDir(), "new.csv")
	for _, args := range [][]string{{"--demo"}, {"--dsn", "sqlite:foo"}, {"--conn", "bad"}, {"--sqlite", "bad"}, {"sql"}, {"--timeout", "3s"}, {"--input", "other"}, {"--limit", "0"}, {"--csv", ""}, {"--title", "x"}} {
		run(t, `[{"x":1}]`, 2, append([]string{"render", "--json"}, args...)...)
	}
	_, msg := run(t, "{\"id\":1}\n{\"private\":2}", 2, "render", "--input", "jsonl", "--json", "--limit", "1", "--csv", newFile)
	if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
	if _, err := os.Stat(newFile); !os.IsNotExist(err) {
		t.Fatal("invalid input wrote a file")
	}
	run(t, "", 2, "query", "--input", "csv", "--json")
}

func TestInteractiveRenderContract(t *testing.T) {
	isolatedCLI(t)
	path := filepath.Join(t.TempDir(), "rows.csv")
	for _, args := range [][]string{
		{}, {"--json"}, {"--format", "json"}, {"--csv", path},
		{"--xlsx", path}, {"--parquet", path}, {"--html", path}, {"--key", "id"}, {"--demo"}, {"--conn", "client"},
	} {
		_, msg := run(t, `[{"id":"private"}]`, 2, append([]string{"render", "--interactive"}, args...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatalf("unexpected diagnostics for %v: %s", args, msg)
		}
	}
	run(t, "", 2, "render", "--interactive", "--format", "csv")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("interactive mode created a file")
	}
	out, _ := run(t, "", 0, "--help", "--json")
	var guide struct {
		Render struct {
			Outputs     []string
			Interactive string
		}
	}
	if json.Unmarshal([]byte(out), &guide) != nil || !slices.Contains(guide.Render.Outputs, "--interactive") || guide.Render.Interactive == "" {
		t.Fatal("missing interactive render discovery")
	}
	help, stderr := run(t, "", 0, "--help")
	if stderr != "" || !strings.Contains(help, "left/right change rows") || !strings.Contains(out, "/ finds a field") {
		t.Fatal("missing record controls in text or JSON help")
	}
	// Redirected render still defaults to JSON, with no terminal UI.
	out, _ = run(t, `[{"x":1}]`, 0, "render", "--interactive=false")
	if !json.Valid([]byte(out)) || !strings.Contains(out, `"rows":[["1"]]`) {
		t.Fatal(out)
	}
}

func TestReportPresetPreviewAndExport(t *testing.T) {
	isolatedCLI(t)
	dir := saveReportSQL(t, "orders", `SELECT id, status AS label, {{note:text}} AS Label, NULL AS label, total
		FROM orders WHERE id >= {{first:int}} ORDER BY id`)
	savePreset(t, dir, "review", `report = "orders"
defaults = { first = 101, note = "private-value" }
mask = ["LABEL"]
formats = ["html", "csv"]
theme = "team.json"`)
	if err := os.WriteFile(filepath.Join(dir, "team.json"), []byte(`{"version":1,"title":"Dispatch review"}`), 0600); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	t.Chdir(dest)
	preview := []string{"--demo", "report", "preview", "--preset", "review", "--limit", "2"}
	out, _ := run(t, "", 0, append(preview, "--json")...)
	if strings.TrimSpace(out) != `{"columns":["id","label","Label","label","total"],"row_count":2,"rows":[["101","[REDACTED]","[REDACTED]",null,"92.75"],["102","[REDACTED]","[REDACTED]",null,"154.25"]],"truncated":true}` {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, append(preview, "--format", "table", "--mask", "total", "--param", "first=107")...)
	if !strings.Contains(out, "107") || strings.Count(out, "[REDACTED]") != 3 || strings.Contains(out, "private") {
		t.Fatal(out)
	}
	if entries, err := os.ReadDir(dest); err != nil || len(entries) != 0 {
		t.Fatal("preview left files", entries, err)
	}

	// Neither the stricter mask nor the override carries over from preview.
	exportArgs := []string{"--demo", "report", "run", "--preset", "review", "--json"}
	out, _ = run(t, "", 0, append(exportArgs, "--output-dir", dest)...)
	var receipt export.Summary
	if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt.RowCount != 7 || receipt.Truncated ||
		len(receipt.Files) != 2 || strings.Contains(out, "private-value") || strings.Contains(out, "SELECT") {
		t.Fatal(out)
	}
	stem, ok := strings.CutSuffix(receipt.Files[0], ".csv")
	if !ok || !strings.HasPrefix(stem, filepath.Join(dest, "orders-")) || receipt.Files[1] != stem+".html" {
		t.Fatal(receipt.Files)
	}
	for _, path := range receipt.Files {
		data, err := os.ReadFile(path)
		if err != nil || bytes.Contains(data, []byte("private")) || bytes.Count(data, []byte("[REDACTED]")) != 14 ||
			!bytes.Contains(data, []byte("92.75")) || !bytes.Contains(data, []byte("107")) {
			t.Fatal("unexpected masked report", path, err)
		}
		if path == receipt.Files[0] && bytes.Count(data, []byte(`"[REDACTED]","[REDACTED]",\N`)) != 7 {
			t.Fatal("missing masked CSV rows or NULLs")
		}
		if path == receipt.Files[1] && (!bytes.Contains(data, []byte("Dispatch review")) || bytes.Count(data, []byte("SQL NULL")) != 7) {
			t.Fatal("missing HTML theme or NULLs")
		}
	}

	out, _ = run(t, "", 0, append(exportArgs, "--csv", "new.csv", "--html", "new.html", "--mask", "id,total", "--param", "first=107")...)
	if strings.TrimSpace(out) != `{"row_count":1,"truncated":false,"files":["new.csv","new.html"],"metadata":{"scope":"query_result","completeness":"complete","limit":0,"output_truncated":false,"masked_columns":[0,1,2,3,4]}}` {
		t.Fatal(out)
	}
	for _, path := range []string{"new.csv", "new.html"} {
		data, err := os.ReadFile(path)
		if err != nil || bytes.Count(data, []byte("[REDACTED]")) != 4 || bytes.Contains(data, []byte("private")) {
			t.Fatal("CLI masks must extend preset masks", path, err)
		}
	}

	// A plain template still requires its own parameters and masks.
	run(t, "", 2, "--demo", "report", "preview", "orders")
	out, _ = run(t, "", 0, "--demo", "report", "preview", "orders", "--param", "note=visible", "--param", "first=107")
	if !strings.Contains(out, "visible") || strings.Contains(out, "[REDACTED]") {
		t.Fatal(out)
	}
}

func TestReportDryRunHelp(t *testing.T) {
	help, _ := run(t, "", 0, "--help")
	if !strings.Contains(help, "--dry-run") || !strings.Contains(help, "report run offline") || !strings.Contains(help, "live sample") {
		t.Fatal("missing offline plan or live preview guidance")
	}
	out, _ := run(t, "", 0, "--help", "--json")
	var guide struct {
		Flags  map[string]any
		Report struct {
			DryRun struct {
				Commands []string
				Offline  bool
				Result   string
			} `json:"dry_run"`
		}
		Templates struct{ Offline []string }
	}
	if err := json.Unmarshal([]byte(out), &guide); err != nil {
		t.Fatal(err)
	}
	plan := guide.Report.DryRun
	if guide.Flags["dry-run"] == nil || !plan.Offline || !strings.Contains(plan.Result, "deferred") ||
		!slices.Equal(plan.Commands, []string{"report --dry-run", "report run NAME --dry-run", "report deliver NAME --dry-run"}) ||
		!slices.Contains(guide.Templates.Offline, "report run NAME --dry-run") {
		t.Fatal("missing dry run discovery")
	}
}

func TestConnectionsAddClient(t *testing.T) {
	isolatedKeyringCLI(t)
	const dsn = "postgres://user:never_print@database.invalid/db"
	t.Setenv("ACME_PROD_URL", dsn)
	file := filepath.Join(t.TempDir(), "local.db")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		History:     true,
		Connections: []config.Connection{{Name: "dev", Env: "DEV_URL"}, {Name: "Dev", Env: "OTHER_URL"}},
		Clients: []config.Client{
			{Name: "Acme", Profiles: []string{"Dev"}},
			{Name: "acme", Profiles: []string{"dev"}, Queries: []config.ClientResource{{Name: "orders"}}},
		},
		Snippets: map[string]string{"orders": "SELECT 1"},
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	form := readCommandHelp(t, "connections add").Forms[0]
	if flag := form.Flags["client"]; flag == nil || flag.Required || flag.Repeatable || flag.Type != "string" {
		t.Fatal("missing optional client name")
	}
	for _, path := range []string{"connections list", "connections migrate", "connections remove", "clients"} {
		if readCommandHelp(t, path).Forms[0].Flags["client"] != nil {
			t.Errorf("%s advertises --client", path)
		}
	}
	out, _ := run(t, "", 0, "connections", "add", "acme-prod", "--client", "acme", "--env", "ACME_PROD_URL", "--production", "--json")
	checkHelpSchema(t, form.Result, out, true)
	if strings.TrimSpace(out) != `{"action":"add","client":"acme","name":"acme-prod"}` {
		t.Fatal("expected only public names and action")
	}
	out, _ = run(t, "", 0, "connections", "add", "local", "--sqlite", file, "--client=Acme", "--format", "table")
	if strings.TrimSpace(out) != "Saved local for client Acme" {
		t.Fatal(out)
	}
	out, _ = run(t, dsn, 0, "connections", "add", "remote", "--client", "acme", "--keyring", "--ssh", "reader@jump.invalid", "--json")
	if strings.TrimSpace(out) != `{"action":"add","client":"acme","name":"remote"}` || strings.Contains(readProfileConfig(t), "never_print") {
		t.Fatal("unexpected keyring receipt or saved credentials")
	}
	saved, err := config.Load()
	if err != nil || len(saved.Connections) != 5 || saved.ActiveConnIndex != 4 || !saved.History ||
		!reflect.DeepEqual(saved.Connections[:2], cfg.Connections) || !reflect.DeepEqual(saved.Snippets, cfg.Snippets) {
		t.Fatal("missing profile or changed unrelated configuration")
	}
	cfg.Clients[0].Profiles = []string{"Dev", "local"}
	cfg.Clients[1].Profiles = []string{"dev", "acme-prod", "remote"}
	if !reflect.DeepEqual(saved.Clients, cfg.Clients) || saved.Connections[2].Env != "ACME_PROD_URL" ||
		saved.Connections[3].Database != file || saved.ActiveConnection().SSH == nil || saved.ActiveConnection().Keyring == "" {
		t.Fatal("wrong ownership or lost source settings")
	}
	if got, err := saved.ActiveConnection().ResolveDSN(); err != nil || got != dsn {
		t.Fatal("keyring entry was not saved")
	}
	run(t, "", 0, "config", "check", "--json")
	out, _ = run(t, "", 0, "clients", "acme", "--json")
	if !strings.Contains(out, `{"name":"acme-prod","production":true,"status":"ok"},{"name":"remote","production":false,"status":"ok"}`) ||
		strings.Contains(out, "local") || strings.Contains(out, "never_print") {
		t.Fatal("client discovery disagrees with saved membership")
	}
	browser := connmanager.New(saved)
	browser.SetSize(100, 36)
	browser.SetActive(true)
	view := ansi.Strip(browser.View())
	for _, label := range []string{"PROD  acme / acme-prod", "Acme / local", "SSH  acme / remote"} {
		if !strings.Contains(view, label) {
			t.Errorf("connection browser missing %q", label)
		}
	}
	out, _ = run(t, "", 0, "connections", "add", "standalone", "--env", "STANDALONE_URL", "--json")
	checkHelpSchema(t, form.Result, out, true)
	saved, err = config.Load()
	if err != nil || strings.TrimSpace(out) != `{"action":"add","name":"standalone"}` || !reflect.DeepEqual(saved.Clients, cfg.Clients) {
		t.Fatal("adding without --client changed client memberships or receipt")
	}
}

func TestConnectionsAddClientValidatesBeforeInput(t *testing.T) {
	isolatedKeyringCLI(t)
	const dsn = "postgres://user:never_print@host.invalid/db"
	run(t, "", 2, "connections", "add", "new", "--env", "DEV_URL", "--client", "North")
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("missing client must not create a config")
	}
	cfg := &config.Config{
		Connections: []config.Connection{{Name: "dev", Env: "DEV_URL"}},
		Clients:     []config.Client{{Name: "North", Profiles: []string{"dev"}}, {Name: "South", Profiles: []string{"reserved"}}},
	}
	reject := func(args ...string) {
		t.Helper()
		if err := config.Save(cfg); err != nil {
			t.Fatal(err)
		}
		before := readProfileConfig(t)
		in := strings.NewReader(dsn)
		var out, stderr bytes.Buffer
		code := Run(t.Context(), "test", append([]string{"--json"}, args...), in, &out, &stderr)
		if code != 2 || in.Len() != len(dsn) || out.Len() != 0 || !json.Valid(stderr.Bytes()) ||
			strings.Contains(stderr.String(), "never_print") || readProfileConfig(t) != before {
			t.Errorf("%v: expected a safe usage error before input or save", args)
		}
	}
	for _, args := range [][]string{
		{"new", "--client", "north"}, {"new", "--client", " North"}, {"new", "--client="}, {"new", "--client"},
		{"new", "--client", dsn}, {dsn, "--client", "North"}, {" new", "--client", "North"},
		{"dev", "--client", "North"}, {"reserved", "--client", "North"},
		{"new", "--client", "North", "--client", "South"}, {"new", "--client", "North", "--production=" + dsn},
	} {
		reject(append([]string{"connections", "add", "--keyring"}, args...)...)
	}
	reject("connections", "add", "new", "--env", dsn, "--client", "North")
	reject("connections", "list", "--client", "North")
	reject("connections", "remove", "dev", "--yes", "--client", "North")
	reject("connections", "migrate", "dev", "--keyring", "--yes", "--client", "North")
	reject("clients", "--client", "North")
	reject("--demo", "ping", "--client", "North")
	reject("--client", "North")
	for _, invalid := range []config.Client{
		{Name: "North", Profiles: []string{"other"}},
		{Name: "Other", Profiles: []string{"dev"}},
		{Name: "Other", Profiles: []string{dsn}},
	} {
		cfg.Clients = append(cfg.Clients[:2], invalid)
		reject("connections", "add", "new", "--client", "North", "--keyring")
	}
	if users, err := keyring.ListUsers("lazydb"); err != nil || len(users) != 0 {
		t.Fatal("invalid client assignment provisioned a secret")
	}
	// A reference left by a removal can be restored in place by its owner.
	cfg.Clients = cfg.Clients[:2]
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	run(t, "", 0, "connections", "add", "reserved", "--client", "South", "--env", "SOUTH_URL")
	run(t, "", 0, "config", "check")
	saved, err := config.Load()
	if err != nil || !reflect.DeepEqual(saved.Clients, cfg.Clients) {
		t.Fatal("duplicated or reassigned an existing reference")
	}
}

func TestClientsOffline(t *testing.T) {
	isolatedCLI(t)
	if out, _ := run(t, "", 0, "clients", "--json"); strings.TrimSpace(out) != `{"clients":[]}` {
		t.Fatal(out)
	}
	const ref = "dsn-0123456789abcdef0123456789abcdef"
	t.Setenv("PRIVATE_URL", "postgres://private_user:private_password@host/db")
	cfg := &config.Config{
		Connections: []config.Connection{
			{Name: "north-prod", Production: true, Keyring: ref},
			{Name: "south-dev", Env: "PRIVATE_URL"},
		},
		Snippets: map[string]string{"lookup": "SELECT 'private'"},
		Clients: []config.Client{
			{Name: "North", Profiles: []string{"north-prod"}, Queries: []config.ClientResource{{Name: "lookup", Label: "Orders"}}, Reports: []config.ClientResource{{Name: "sales"}}},
			{Name: "South", Profiles: []string{"south-dev"}, Aliases: config.ClientAliases{"erp": "south-dev", "dev": "south-dev"}},
		},
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	// Discovery checks filenames only. Even a malformed template is listed.
	saveReportSQL(t, "sales", "SELECT {{private:invalid}}")
	run(t, "", 0, "config", "check")
	out, _ := run(t, "", 0, "clients", "North", "--json")
	checkHelpSchema(t, readCommandHelp(t, "clients").Forms[0].Result, out, true)
	const want = `{"clients":[{"name":"North","profiles":[{"name":"north-prod","production":true,"status":"ok"}],"queries":[{"name":"lookup","label":"Orders","status":"ok"}],"reports":[{"name":"sales","status":"ok"}]}]}`
	if strings.TrimSpace(out) != want {
		t.Fatal(out)
	}
	for _, format := range []string{"table", "json"} {
		out, _ = run(t, "", 0, "clients", "--format", format)
		if !strings.Contains(out, "South/dev") || !strings.Contains(out, "South/erp") || !strings.Contains(out, "North") || strings.Contains(strings.ToLower(out), "private") || strings.Contains(out, ref) || strings.Contains(out, "SELECT") {
			t.Fatal(out)
		}
	}
	checkHelpSchema(t, readCommandHelp(t, "clients").Forms[0].Result, out, true)
	if !strings.Contains(out, `"aliases":["South/dev","South/erp"]`) {
		t.Fatal("expected sorted, qualified aliases", out)
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		script, _ := run(t, "", 0, "completion", shell)
		if strings.Contains(script, "South/") || strings.Contains(script, "south-dev") {
			t.Fatal("completion disclosed a local target")
		}
	}
	for _, args := range [][]string{
		{"clients", "north"}, {"clients", ""}, {"clients", "North", "South"}, {"clients", "postgres://private@host/db"},
		{"clients", "--demo=false"}, {"clients", "--demo=private"}, {"clients", "--conn", "north-prod"}, {"clients", "--dsn", "private"}, {"clients", "--timeout", "2s"}, {"clients", "--json"},
	} {
		_, msg := run(t, "", 2, append([]string{"--json"}, args...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	out, _ = run(t, "", 0, "--help", "--json")
	if !strings.Contains(out, "clients [NAME] --json") || !strings.Contains(out, "--conn acme/prod") ||
		!strings.Contains(readCommandHelp(t, "doctor").Forms[0].Flags["conn"].Description, "CLIENT/ALIAS") {
		t.Fatal("missing offline discovery guide")
	}
}

const testSecretRef = "op://work/acme/database_url"

func fakeOP(t *testing.T) string {
	t.Helper()
	return fakeSecretProvider(t, testSecretRef)
}

func fakeSecretProvider(t *testing.T, ref string) string {
	t.Helper()
	isolatedCLI(t)
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake executable")
	}
	dir, err := filepath.Abs("../secretref/testdata")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("PATH", dir)
	t.Setenv("LAZYDB_FAKE_LOG", log)
	t.Setenv("LAZYDB_FAKE_REF", ref)
	t.Setenv("LAZYDB_FAKE_MODE", "")
	t.Setenv("LAZYDB_FAKE_VALUE", "do_not_emit")
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	return log
}

func TestSecretRefOfflineCLI(t *testing.T) {
	log := fakeOP(t)
	out, _ := run(t, "", 0, "connections", "add", "acme-prod", "--secret-ref", testSecretRef, "--production", "--json")
	if strings.TrimSpace(out) != `{"action":"add","name":"acme-prod"}` {
		t.Fatal("unexpected profile receipt")
	}
	cfg, err := config.Load()
	if err != nil || len(cfg.Connections) != 1 || cfg.Connections[0] != (config.Connection{Name: "acme-prod", SecretRef: testSecretRef, Production: true}) {
		t.Fatal("expected only public metadata")
	}
	out, _ = run(t, "", 0, "connections", "--json")
	if strings.TrimSpace(out) != `{"connections":["acme-prod"]}` {
		t.Fatal("expected names only")
	}
	form := readCommandHelp(t, "connections add").Forms[0]
	if form.Flags["secret-ref"] == nil || !strings.Contains(form.Flags["secret-ref"].Description, "op://") || !slices.Contains(form.ExactlyOne, "secret-ref") {
		t.Fatal("missing secret reference in scoped help")
	}
	for _, args := range [][]string{
		{"--help", "--json"}, {"config", "check"}, {"doctor"}, {"clients"}, {"completion", "bash"},
		{"--conn", "acme-prod", "report", "SELECT 1", "--csv", "unused.csv", "--dry-run"},
		{"--conn", "acme-prod", "sql", "SELECT 1"}, {"connections", "add", "local", "--env", "LAZYDB_DSN"},
		{"--conn", "local", "ping"}, {"connections", "add", "tunnel", "--secret-ref", testSecretRef, "--ssh", "reader@jump.invalid"},
	} {
		run(t, "", 0, args...)
	}
	cfg, err = config.Load()
	if err != nil || cfg.ActiveConnection().SSH == nil || cfg.ActiveConnection().SecretRef != testSecretRef {
		t.Fatal("lost SSH settings")
	}
	before := readProfileConfig(t)
	for _, args := range [][]string{
		{"connections", "add", "acme-prod", "--secret-ref", testSecretRef},
		{"--secret-ref", testSecretRef}, {"--secret-ref=do_not_emit"},
		{"connections", "add", "bad", "--secret-ref", testSecretRef, "--production=do_not_emit"},
		{"connections", "add", "bad", "--secret-ref", ""},
		{"connections", "add", "bad", "--secret-ref", "op://work/do_not_emit"},
		{"connections", "add", "bad", "--secret-ref", "postgres://u:do_not_emit@host/db"},
		{"connections", "add", "bad", "--secret-ref", testSecretRef, "--keyring"},
		{"connections", "add", "bad", "--secret-ref", testSecretRef, "--env", "LAZYDB_DSN"},
		{"connections", "add", "bad", "--secret-ref", testSecretRef, "--sqlite", "unused.db"},
		{"connections", "add", "bad", "--secret-ref", testSecretRef, "--secret-ref", testSecretRef},
		{"connections", "migrate", "acme-prod", "--keyring", "--yes"},
		{"connections", "remove", "acme-prod", "--secret-ref", testSecretRef, "--yes"},
		{"ping", "--secret-ref", testSecretRef}, {"mcp", "--conn", "local", "--secret-ref", testSecretRef},
	} {
		_, msg := run(t, "", 2, args...)
		if strings.Contains(msg, "do_not_emit") || readProfileConfig(t) != before {
			t.Fatal("invalid arguments disclosed values or changed configuration")
		}
	}
	run(t, "", 0, "connections", "remove", "acme-prod", "--yes")
	path, _ := config.Path()
	if err := os.WriteFile(path, []byte(`{"connections":[{"name":"bad","secret_ref":"op://work/do_not_emit","env":"LAZYDB_DSN"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	runDoctor(t, "profile_secret_ref")
	for _, args := range [][]string{{"config", "check"}, {"--conn", "bad", "ping"}} {
		code := 2
		if args[0] == "--conn" {
			code = 1
		}
		if _, msg := run(t, "", code, args...); strings.Contains(msg, "do_not_emit") {
			t.Fatal("invalid profile leaked")
		}
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("offline command, unrelated target or invalid profile invoked op")
	}
}

func TestDoctorMissingSecretProvider(t *testing.T) {
	log := fakeSecretProvider(t, testSecretRef)
	run(t, "", 0, "connections", "add", "reader", "--secret-ref", testSecretRef)
	runDoctor(t, "")
	run(t, "", 0, "connections", "--json")
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("offline discovery read a reference")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	runDoctor(t, "")
	report := runDoctor(t, "provider_missing", "--ping", "--conn", "reader")
	if report.Driver != "" || report.Error["message"] != "Install the provider CLI and check PATH in the session running lazydb." {
		t.Fatal("missing executable should stop before driver selection")
	}
	_, diagnostic := run(t, "", 1, "doctor", "--ping", "--conn", "reader", "--format", "table")
	if !strings.Contains(diagnostic, "provider CLI") || strings.Contains(diagnostic, dir) || strings.Contains(diagnostic, testSecretRef) {
		t.Fatal("unsafe or missing human diagnosis")
	}
}

func TestSecretRefFailuresCLI(t *testing.T) {
	checkProviderCLI(t, testSecretRef, "read "+testSecretRef)
}

func checkProviderCLI(t *testing.T, ref, call string) {
	t.Helper()
	log := fakeSecretProvider(t, ref)
	scheme, _, _ := strings.Cut(ref, "://")
	form := readCommandHelp(t, "connections add").Forms[0]
	if flag := form.Flags["secret-ref"]; flag == nil || !strings.Contains(flag.Description, scheme+"://") {
		t.Fatal("provider missing from offline help")
	}
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv("LAZYDB_AUDIT_DIR", dir)
	run(t, "", 0, "connections", "add", "acme", "--secret-ref", ref)
	run(t, "", 0, "connections", "add", "jump", "--secret-ref", ref, "--ssh", "reader@jump.invalid")
	run(t, "", 0, "connections", "add", "other", "--secret-ref", "op://other/unused/url")
	run(t, "", 0, "config", "check", "--json")
	run(t, "", 0, "connections", "--json")
	run(t, "", 0, "--conn", "acme", "report", "SELECT 1", "--csv", "unused.csv", "--dry-run")
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("offline operations invoked provider")
	}
	before := readProfileConfig(t)
	t.Setenv("LAZYDB_FAKE_MODE", "locked")
	t.Setenv("LAZYDB_FAKE_VALUE", "postgres://do_not_emit:do_not_emit@host/db")
	for _, args := range [][]string{
		{"--conn", "acme", "ping"}, {"--conn", "acme", "mcp"}, {"--conn", "acme", "query", "SELECT 1"},
		{"diff", "--from", "acme", "--to", "other"},
	} {
		if _, msg := run(t, "", 1, args...); strings.Contains(msg, "do_not_emit") || !json.Valid([]byte(msg)) {
			t.Fatal("provider failure leaked")
		}
	}
	runDoctor(t, "secret_unavailable", "--ping", "--conn", "acme")
	t.Setenv("LAZYDB_FAKE_MODE", "")
	if _, msg := run(t, "", 1, "--conn", "jump", "ping"); !strings.Contains(msg, "known_hosts") || strings.Contains(msg, "do_not_emit") {
		t.Fatal("missing or unsafe SSH setup error")
	}
	t.Setenv("LAZYDB_FAKE_VALUE", "mysql://do_not_emit:do_not_emit@host/db?invalid=do_not_emit")
	if _, msg := run(t, "", 1, "--conn", "acme", "ping"); !strings.Contains(msg, "cannot open saved database connection") || strings.Contains(msg, "do_not_emit") {
		t.Fatal("driver error was not redacted")
	}
	t.Setenv("LAZYDB_FAKE_VALUE", db.DemoDSN)
	if _, msg := run(t, "", 1, "--conn", "acme", "ping"); !strings.Contains(msg, "server database URL") {
		t.Fatal("invalid field did not fail closed")
	}
	calls, err := os.ReadFile(log)
	if err != nil || string(calls) != strings.Repeat(call+"\n", 8) {
		t.Fatal("unexpected provider arguments or lookup count")
	}
	t.Setenv("LAZYDB_FAKE_MODE", "slow")
	if _, msg := run(t, "", 1, "--conn", "acme", "ping", "--timeout", "100ms"); !strings.Contains(msg, `"code":"timeout"`) {
		t.Fatal("CLI deadline excluded provider")
	}
	t.Setenv("PATH", t.TempDir())
	run(t, "", 1, "mcp", "--conn", "acme")
	events, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil || bytes.Contains(events, []byte("do_not_emit")) || bytes.Contains(events, []byte(ref)) || readProfileConfig(t) != before {
		t.Fatal("lookup left a value in the config or audit log")
	}
}

func TestClientAliasSelection(t *testing.T) {
	isolatedCLI(t)
	schemaFile(t, "north", "CREATE TABLE t(id INT); INSERT INTO t VALUES (11)")
	schemaFile(t, "south", "CREATE TABLE t(id INT); INSERT INTO t VALUES (22)")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Connections[0].Name = "legacy/north"
	cfg.Clients = []config.Client{
		{Name: "acme", Profiles: []string{"legacy/north"}, Aliases: config.ClientAliases{"prod": "legacy/north"}},
		{Name: "beta", Profiles: []string{"south"}, Aliases: config.ClientAliases{"prod": "south"}},
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	before := readProfileConfig(t)
	for name, want := range map[string]string{"acme/prod": "11", "beta/prod": "22", "legacy/north": "11"} {
		out, _ := run(t, "", 0, "--conn", name, "query", "SELECT id FROM t", "--json")
		if !strings.Contains(out, `"rows":[["`+want+`"]]`) {
			t.Fatal("selected the wrong profile", name, out)
		}
	}
	runDoctor(t, "", "--ping", "--conn", "acme/prod")
	run(t, "", 0, "mcp", "--conn", "acme/prod")
	if out, _ := run(t, "", 0, "connections", "--json"); strings.Contains(out, "prod") {
		t.Fatal("alias listed as a saved profile")
	}
	policy := filepath.Join(t.TempDir(), "policy.toml")
	for name, code := range map[string]int{"acme/prod": 2, "legacy/north": 0} {
		if err := os.WriteFile(policy, []byte("profile='"+name+"'\nmode='catalog'\ntools=['ping']"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, msg := run(t, "", code, "mcp", "--policy", policy); strings.Contains(msg, name) {
			t.Fatal("exposed policy selector", msg)
		}
	}
	for _, args := range [][]string{
		{"ping", "--conn", "acme/prod", "--conn", "beta/prod", "--json", "--json"},
		{"connections", "remove", "acme/prod", "--yes"},
		{"connections", "migrate", "acme/prod", "--keyring", "--yes"},
		{"connections", "add", "acme/prod", "--env", "OTHER"},
		{"diff", "--from", "acme/prod", "--to", "south"},
	} {
		run(t, "", 2, args...)
	}
	if readProfileConfig(t) != before {
		t.Fatal("selector mutated config.json")
	}
}

func TestClientAliasFailsClosed(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	t.Setenv("DB_FIXTURE", db.DemoDSN)
	for _, tc := range []struct {
		target string
		saved  []string
	}{
		{"other", []string{"owned", "other"}},
		{"owned", []string{"other"}},
		{"owned", []string{"owned", "owned", "other"}},
		{"owned", []string{"owned", "acme/prod", "other"}},
		{"postgres://private@host/db", []string{"owned", "other"}},
	} {
		cfg := &config.Config{Clients: []config.Client{
			{Name: "acme", Profiles: []string{"owned"}, Aliases: config.ClientAliases{"prod": tc.target}},
			{Name: "beta", Profiles: []string{"other"}},
		}}
		for _, name := range tc.saved {
			cfg.AddConnection(config.Connection{Name: name, Env: "DB_FIXTURE"})
		}
		if err := config.Save(cfg); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"config", "check"}, {"--conn", "acme/prod", "ping"}, {"--conn", "prod", "ping"}} {
			_, msg := run(t, "", 2, append(args, "--json")...)
			if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
				t.Fatal("unsafe alias diagnostic", msg)
			}
		}
		_, msg := run(t, "", 1, "doctor", "--ping", "--conn", "acme/prod", "--json")
		if !strings.Contains(msg, `"name":"ping","status":"skipped"`) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
}

func TestClientsAddEmptyAndLiteralAdd(t *testing.T) {
	isolatedCLI(t)
	list := readCommandHelp(t, "clients")
	add := readCommandHelp(t, "clients add").Forms[0]
	if !slices.Equal(list.Subcommands, []string{"add"}) || list.Forms[0].Flags["profile"] != nil ||
		len(add.Flags) != 3 || add.Flags["profile"] == nil || !add.Flags["profile"].Repeatable || add.Flags["profile"].Required {
		t.Fatal("incorrect scoped client flags")
	}
	out, _ := run(t, "", 0, "clients", "add", "add", "--json")
	checkHelpSchema(t, add.Result, out, true)
	if strings.TrimSpace(out) != `{"action":"add","name":"add","profiles":[]}` {
		t.Fatal(out)
	}
	run(t, "", 0, "config", "check", "--json")
	out, _ = run(t, "", 0, "clients", "add", "--json")
	checkHelpSchema(t, list.Forms[0].Result, out, true)
	if strings.TrimSpace(out) != `{"clients":[{"name":"add","profiles":[],"queries":[],"reports":[]}]}` {
		t.Fatal(out)
	}
	for _, args := range [][]string{{"clients", "add", "acme"}, {"clients"}, {"clients", "acme"}} {
		out, _ = run(t, "", 0, append(args, "--format", "table")...)
		if !strings.Contains(out, "acme") || !strings.Contains(out, "No profiles") || !strings.Contains(out, "config.json") {
			t.Fatal(out)
		}
	}
}

func TestClientsAddProfilesOffline(t *testing.T) {
	isolatedKeyringCLI(t)
	cfg := &config.Config{
		ActiveConnIndex: 1, History: true, Snippets: map[string]string{"lookup": "SELECT 'private'"},
		Connections: []config.Connection{
			{Name: "live", Env: "UNSET_DEMO_URL"},
			{Name: "Live", Production: true, Keyring: "dsn-0123456789abcdef0123456789abcdef"},
			{Name: "demo, local", Driver: "sqlite", Database: filepath.Join(t.TempDir(), "private-missing.db")},
		},
		Clients: []config.Client{{Name: "North", Profiles: []string{"live"}, Queries: []config.ClientResource{{Name: "lookup"}}}},
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, "", 0, "clients", "add", "north", "--profile", "demo, local", "--profile=Live", "--json")
	checkHelpSchema(t, readCommandHelp(t, "clients add").Forms[0].Result, out, true)
	if strings.TrimSpace(out) != `{"action":"add","name":"north","profiles":["demo, local","Live"]}` {
		t.Fatal(out)
	}
	cfg.Clients = append(cfg.Clients, config.Client{Name: "north", Profiles: []string{"demo, local", "Live"}})
	if got, err := config.Load(); err != nil || !reflect.DeepEqual(got, cfg) {
		t.Fatal("client creation changed unrelated settings or profile order", err)
	}
	run(t, "", 0, "config", "check")
}

func TestClientsAddRejectsPartialChanges(t *testing.T) {
	isolatedCLI(t)
	cfg := &config.Config{
		Connections: []config.Connection{
			{Name: "free", Env: "FREE_URL"}, {Name: "owned", Env: "OWNED_URL"},
			{Name: "twice", Env: "A"}, {Name: "twice", Env: "B"},
			{Name: "broken", Host: "host.invalid", Port: 5432, Database: "fixture", Username: "reader", SSLMode: "private"},
		},
		Clients: []config.Client{{Name: "taken", Profiles: []string{"owned"}}},
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	before := readProfileConfig(t)
	invalid := [][]string{
		{"clients", "add", "taken"}, {"clients", "add", ""}, {"clients", "add", " space"}, {"clients", "add", "bad\x1b"},
		{"clients", "add", "postgres://private@host/db"}, {"clients", "add", "new", "extra"},
		{"clients", "add", "new", "--profile"}, {"clients", "add", "new", "--dsn", "private"},
		{"clients", "add", "new", "--demo=false"}, {"clients", "add", "new", "--json"},
		{"clients", "add", "--profile", "free"}, {"clients", "taken", "--profile", "free"},
		{"connections", "add", "new", "--env", "A", "--profile", "free"}, {"drivers", "--profile", "free"},
		{"--profile", "free"}, {"--profile=private"},
	}
	for _, name := range []string{"", "free", "FREE", "missing", "owned", "twice", "broken", "postgres://private@host/db"} {
		invalid = append(invalid, []string{"clients", "add", "new", "--profile", "free", "--profile", name})
	}
	for _, args := range invalid {
		_, msg := run(t, "", 2, append([]string{"--json"}, args...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") || readProfileConfig(t) != before {
			t.Fatalf("%v exposed input or changed the config: %s", args, msg)
		}
	}
}

func TestDeliveryHistoryCLI(t *testing.T) {
	isolatedCLI(t)
	for _, cmd := range []string{"report deliver", "mcp"} {
		f := readCommandHelp(t, cmd).Forms[0].Flags["keep-receipts"]
		if f == nil || *f.Minimum != 1 || *f.Maximum != 1000 {
			t.Fatal(cmd, f)
		}
	}
	flags := readCommandHelp(t, "receipts list").Forms[0].Flags
	if flags["conn"] == nil || !slices.Equal(flags["source"].Enum, historySources) || !slices.Equal(flags["verification"].Enum, historyVerification) || !slices.Equal(flags["output-format"].Enum, historyFormats) {
		t.Fatal(flags)
	}
	for _, args := range [][]string{
		{"receipts", "list", "--source=private_value"}, {"receipts", "list", "--verification=private_value"},
		{"receipts", "list", "--source="}, {"receipts", "list", "--output-format=zip", "--output-format=zip"},
		{"query", "--demo", "--source=tui"}, {"receipts", "clear", "--yes", "--verification=unchecked"},
		{"report", "deliver", "orders", "--sqlite=private_value", "--keep-receipts=2", "--zip=private_value.zip", "--output-format=csv"},
		{"mcp", "--grant=private_value", "--keep-receipts=0"},
	} {
		_, msg := run(t, "", 2, append(args, "--json")...)
		if strings.Contains(msg, "private_value") {
			t.Fatal(msg)
		}
	}
}

func TestMCPDiscoveryCLI(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	path := filepath.Join(t.TempDir(), "private_value.toml")
	const body = "[[connections]]\nname='shop'\nprofile='private_value'\nmode='catalog'\ntools=['ping']"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"mcp", "--policy", path}, {"mcp", "--policy", path, "--discovery", path},
		{"mcp", "--discovery", path, "--conn", "private_value"}, {"mcp", "--discovery", path, "--demo=false"},
		{"mcp", "--discovery", path, "--sqlite", "private_value"}, {"mcp", "--discovery", path, "--dsn", "private_value"},
		{"mcp", "--discovery", path, "--timeout", "private_value"}, {"mcp", "--discovery", ""},
		{"mcp", "--discovery", path + ".missing"}, {"mcp", "--discovery", path, "--discovery", path},
		{"mcp", "--discovery", "-"}, {"mcp", "--discovery", path, "--json"}, {"query", "--discovery", path, "SELECT private_value"},
	} {
		if _, msg := run(t, "", 2, args...); !json.Valid([]byte(msg)) || strings.Contains(msg, "private_value") {
			t.Fatal(msg)
		}
	}
	t.Setenv("LAZYDB_DSN", "invalid")
	if out, _ := run(t, "", 0, "mcp", "--discovery", path); out != "" {
		t.Fatal("unexpected discovery output before initialization")
	}
	for _, args := range [][]string{{"--help"}, {"--help", "--json"}, {"help", "mcp", "--json"}, {"completion", "bash"}, {"completion", "zsh"}, {"completion", "fish"}} {
		out, _ := run(t, "", 0, args...)
		if !strings.Contains(out, "discovery") || slices.Contains(args, "--json") && !strings.Contains(out, "list_connections") {
			t.Fatalf("missing discovery guide for %v", args)
		}
	}
}

func TestActivityWarningStaysOffProtocol(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_ACTIVITY", "1")
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Dir(path)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Dir(path), []byte("private_value"), 0600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	code := Run(t.Context(), "test", []string{"mcp", "--demo"}, strings.NewReader(""), &out, &stderr)
	if code != 0 || out.Len() != 0 || !json.Valid(stderr.Bytes()) || strings.TrimSpace(stderr.String()) != `{"warning":"lazydb could not open the private activity store"}` {
		t.Fatalf("unexpected activity warning or protocol output: %d %q %q", code, out.String(), stderr.String())
	}
}

func TestPagedRenderFlags(t *testing.T) {
	t.Setenv("LAZYDB_DSN", "invalid")
	for _, args := range [][]string{
		{"render", "--paged", "--file", "test.csv"},
		{"render", "--paged", "--interactive"},
		{"render", "--paged", "--interactive", "-f", "-"},
		{"render", "--input", "parquet", "--json"},
		{"stats", "--paged", "-f", "test.csv"},
		{"render", "--column", "id"},
		{"render", "--paged", "--interactive", "--demo", "-f", "test.csv"},
		{"render", "--paged", "--interactive", "--json", "-f", "test.csv"},
		{"render", "--paged", "--interactive", "--csv", "new.csv", "-f", "test.csv"},
		{"render", "--paged", "--interactive", "--input", "parquet", "-f", "test.parquet"},
	} {
		_, msg := run(t, "private", 2, args...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(args, msg)
		}
	}
	out, _ := run(t, "", 0, "--help", "--json")
	var guide struct {
		Render struct {
			Paged struct {
				Input       []string
				MaxPageRows int `json:"max_page_rows"`
			}
		}
	}
	if err := json.Unmarshal([]byte(out), &guide); err != nil || !slices.Contains(guide.Render.Paged.Input, "parquet") || guide.Render.Paged.MaxPageRows == 0 {
		t.Fatal("missing paged render guide")
	}
	flags := readCommandHelp(t, "render").Forms[0].Flags
	if !slices.Contains(flags["input"].Enum, "parquet") || !flags["column"].Repeatable || !slices.Contains(flags["paged"].Requires, "file") {
		t.Fatal("missing scoped help")
	}
}

func TestIncrementalReportCLIValidation(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(t.TempDir())
	saveReportSQL(t, "orders", maskedWindowSQL)
	base := []string{"--json", "report", "incremental", "orders", "--conn", "reader", "--param", "note=private_value", "--csv", "test.csv", "--upper", "105"}
	for _, flags := range [][]string{
		{"--reset"}, {"--yes"}, {"--reset", "--yes"}, {"--lower", "101", "--reset"},
		{"--lower", "private_value"}, {"--lower", "105"}, {"--lower", "106"},
		{"--lower", "101", "--param", "lower=102"}, {"--param", "upper=private_value"},
		{"--lower=100", "--lower=101"}, {"--upper=106"}, {"--conn", "second"},
		{"--demo"}, {"--dsn", "private_url"}, {"--limit", "0"}, {"--limit=private_value"},
		{"--file", "private_path"}, {"--html", "test.html"}, {"--output-dir", "."}, {"--keep-receipts", "3"},
		{"--format", "csv"}, {"--mask="}, {"--mask", "email", "--suggest-masks"}, {"--private_flag"},
	} {
		_, msg := run(t, "", 2, slices.Concat(base, flags)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private_") {
			t.Fatal(msg)
		}
	}
	for _, flags := range [][]string{
		{"report", "incremental", "orders", "--csv", "test.csv", "--upper", "105"},
		{"report", "run", "orders", "--csv", "test.csv", "--upper", "105"},
		{"query", "--reset", "--demo"}, {"--lower=private_value"},
	} {
		run(t, "", 2, flags...)
	}
	if _, err := os.Stat("test.csv"); !os.IsNotExist(err) {
		t.Fatal("validation wrote files")
	}
}

type rejectedQuery struct {
	db.Backend
	calls []string
	err   error
}

func (b *rejectedQuery) ReadQuery(_ context.Context, sql string, _ int) (*db.QueryResult, error) {
	b.calls = append(b.calls, sql)
	return nil, b.err
}

func TestQueryDiagnostics(t *testing.T) {
	isolatedCLI(t)
	const sql = "SELECT '東京',\n  private_column"
	const secret = "private_value\r\n\x1b[2J"
	b := &rejectedQuery{err: &pgconn.PgError{Code: "42703", Position: 16, Message: secret, Hint: secret, Detail: secret}}
	var out, stderr bytes.Buffer
	p := printer{out: &out, err: &stderr, machine: true}
	err := p.database(t.Context(), b, "query", nil, sql, options{limit: 1})
	if err == nil || out.Len() != 0 || len(b.calls) != 1 || b.calls[0] != sql {
		t.Fatal("changed, retried or published a failed statement")
	}
	report(&stderr, true, 1, databaseError(t.Context(), err, errcode.Failed))
	msg := stderr.String()
	checkErrorCode(t, msg, "operation_failed", "stop")
	checkHelpSchema(t, readCommandHelp(t, "query").ErrorSchema, msg, true)
	for _, want := range []string{`"category":"missing_object"`, `"position":16`, `"line":2`, `"column":3`, `"sqlstate":"42703"`, `"hint":"Check the schema`} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %s in %s", want, msg)
		}
	}
	stderr.Reset()
	report(&stderr, false, 1, err)
	if strings.Contains(msg+stderr.String(), "private") || strings.Contains(msg, `\u001b`) ||
		!strings.Contains(stderr.String(), "line 2, column 3") {
		t.Fatal("unsafe or incomplete query error")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	stderr.Reset()
	report(&stderr, true, 1, databaseError(ctx, err, errcode.Failed))
	checkErrorCode(t, stderr.String(), "cancelled", "stop")
	if strings.Contains(stderr.String(), "position") || strings.Contains(stderr.String(), "42703") {
		t.Fatal("cancelled query retained a stale driver position")
	}

	for _, format := range []string{"json", "table"} {
		_, msg = run(t, "SELECT private_identifier FROM orders", 1, "--demo", "query", "--format", format)
		if strings.Contains(msg, "private") || !strings.Contains(msg, "Query failed") {
			t.Fatal("unsafe SQLite error")
		}
		if format == "json" && (!strings.Contains(msg, `"category":"unknown"`) || strings.Contains(msg, `"position"`)) {
			t.Fatal("guessed cause or position from generic SQLITE_ERROR")
		}
	}
}
