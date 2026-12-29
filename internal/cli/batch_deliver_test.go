package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/audit"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/testutil"
)

func TestBatchDeliverOffline(t *testing.T) {
	reports := clientThemes(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Connections[1].Production = true
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MASK_TEST_URL", "")
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	dir := testutil.RealTempDir(t)
	t.Setenv(audit.Environment, filepath.Join(dir, "audit"))
	saveReportSQL(t, "orders", "SELECT {{month:month}} AS email, 'private' AS tag")
	doc := readCommandHelp(t, "batch deliver")
	form := doc.Forms[0]
	if !form.Flags["output-format"].Required || !form.Flags["output-dir"].Required ||
		form.Flags["require-complete"].Default != "true" || !form.Flags["require-mask"].Repeatable ||
		!slices.Equal(form.AtLeastOne, []string{"clients", "target"}) || form.Flags["zip"] != nil || form.Flags["preset"] != nil {
		t.Fatal("unexpected batch deliver flags")
	}
	base := []string{"batch", "deliver", "orders", "--dry-run", "--json", "--output-dir", filepath.Join(dir, "missing")}
	args := append(slices.Clone(base), "--output-format=html", "--param=month=2026-03")
	for _, invalid := range [][]string{
		{}, {"--clients=acme,acme"}, {"--clients=acme", "--target=acme/prod"},
		{"--target=reader", "--target=acme/prod"}, {"--clients=beta", "--allow-production"}, {"--target=beta/prod"},
		{"--target=reader", "--conn=reader"}, {"--target=reader", "--demo"}, {"--target=reader", "--zip=private.zip"},
		{"--target=reader", "--output-format=html"}, {"--target=reader", "--require-complete=false"},
		{"--target=reader", "--require-mask=1", "--require-mask=1"}, {"--target=reader", "--require-mask=-1"},
		{"--target=reader", "--mask", "--allow-production"}, {"--target=reader", "--concurrency=9"},
	} {
		_, msg := run(t, "", 2, slices.Concat(args, invalid)...)
		checkHelpSchema(t, doc.ErrorSchema, msg, true)
		if strings.Contains(msg, "private.zip") {
			t.Fatal("invalid delivery echoed a destination")
		}
	}
	run(t, "", 2, append(base, "--target=reader", "--param=month=2026-03")...)
	run(t, "", 2, append(base, "--target=reader", "--param=month=2026-13", "--output-format=html")...)
	run(t, "", 2, "batch", "deliver", "orders", "--target=reader", "--output-format=csv", "--param=month=2026-03", "--output-dir=../out", "--dry-run")
	valid := append(args, "--clients=acme", "--target=beta/prod", "--allow-production", "--mask=secret", "--require-mask=0")
	out, _ := run(t, "", 0, valid...)
	checkHelpSchema(t, form.Result, out, true)
	plan := batchReceipt(t, out)
	if !plan.Deliver || !plan.DryRun || plan.Concurrency != 1 || !plan.RequireComplete || plan.Limit != 0 ||
		plan.Targets[0].MaskCount != 2 || !plan.Targets[1].Production || plan.Targets[1].Status != "planned" ||
		strings.Contains(out, "2026-03") || strings.Contains(out, "secret") || strings.Contains(out, dir) {
		t.Fatal(out)
	}
	if err := os.Remove(filepath.Join(reports, "us.json")); err != nil {
		t.Fatal(err)
	}
	run(t, "", 2, valid...)
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("plan touched the output or audit directory", entries, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(reports), "batch-deliver.key")); !os.IsNotExist(err) {
		t.Fatal("plan created a key", err)
	}
}

func TestBatchDeliverIsolation(t *testing.T) {
	clientThemes(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	markers := []string{"NorthOnly", "SouthOnly"}
	brands := []string{"Mar &amp; Sol", "Hill &amp; Dale"}
	for i, marker := range markers {
		path := schemaFile(t, marker, fmt.Sprintf("CREATE TABLE sales(marker TEXT, month TEXT); INSERT INTO sales VALUES ('%s','2026-02'),('wrong-month','2026-01')", marker))
		cfg.Connections[i].Env = fmt.Sprintf("BATCH_DELIVERY_URL_%d", i)
		t.Setenv(cfg.Connections[i].Env, config.SQLiteDSN(path))
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	saveReportSQL(t, "orders", `SELECT marker, '111' AS email, '222' AS tag, {{note:text}} AS note
		FROM sales WHERE month={{month:month}} /* private_sql */`)
	dir := testutil.RealTempDir(t)
	logDir := filepath.Join(dir, "audit")
	t.Setenv(audit.Environment, logDir)
	args := []string{"batch", "deliver", "orders", "--clients=acme,beta", "--output-dir", dir, "--concurrency=2",
		"--param=month=2026-02", "--param=note=private_param", "--mask=note", "--require-mask=3",
		"--output-format=html", "--output-format=csv", "--require-complete"}
	out, _ := run(t, "", 0, append(args, "--json")...)
	checkHelpSchema(t, readCommandHelp(t, "batch deliver").Forms[0].Result, out, true)
	got := batchReceipt(t, out)
	if got.Succeeded != 2 || got.Failed != 0 || got.ParameterCount != 2 {
		t.Fatal(out)
	}
	manifest, err := os.ReadFile(got.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"private_", "2026-02", "BATCH_DELIVERY_URL", "sqlite:", "NorthOnly", "SouthOnly", "SELECT"} {
		if strings.Contains(out+string(manifest), value) {
			t.Fatalf("unexpected %q in metadata", value)
		}
	}
	for i, item := range got.Targets {
		target := filepath.Join(filepath.Dir(got.Manifest), fmt.Sprintf("target-%03d", i+1))
		if item.Delivery == nil || item.Delivery.ZIP != filepath.Join(target, "report.zip") || item.ReceiptPath != filepath.Join(target, "receipt.json") {
			t.Fatal("wrong target paths", item)
		}
		if files, err := os.ReadDir(target); err != nil || len(files) != 2 {
			t.Fatal("unexpected staging files", files, err)
		}
		for path, mode := range map[string]os.FileMode{target: 0700, item.ReceiptPath: 0600, got.Manifest: 0600} {
			if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != mode {
				t.Fatal("expected private delivery", info, err)
			}
		}
		raw, err := os.ReadFile(item.ReceiptPath)
		want, _ := json.Marshal(item.Delivery)
		if err != nil || !bytes.Equal(bytes.TrimSpace(raw), want) {
			t.Fatal("private receipt differs from batch result", err)
		}
		r, files := readDeliveredZIP(t, string(raw))
		if r.RowCount != 1 || len(r.Files) != 2 || !slices.Equal(r.Metadata.MaskedColumns, []int{i + 1, 3}) ||
			!strings.Contains(files["report.html"], brands[i]) || !strings.Contains(files["report.csv"], []string{"222", "111"}[i]) {
			t.Fatal("wrong profile masks or theme", item.Profile)
		}
		for name, body := range files {
			for _, value := range []string{markers[1-i], brands[1-i], "wrong-month", "private_", "2026-02", "target-", "receipt.json", dir} {
				if strings.Contains(name+body, value) {
					t.Fatalf("unexpected %q in %s", value, name)
				}
			}
			if strings.HasPrefix(name, "report.") && (!strings.Contains(body, markers[i]) || strings.Count(body, "[REDACTED]") != 2) {
				t.Fatal("wrong document rows", item.Profile, name)
			}
		}
	}
	human, _ := run(t, "", 0, append(args, "--format=table")...)
	if strings.Count(human, "Private receipt") != 2 || strings.Count(human, "SHA-256") != 2 {
		t.Fatal(human)
	}
	log, err := os.ReadFile(filepath.Join(logDir, "audit.jsonl"))
	if err != nil || !bytes.Contains(log, []byte(`"action":"batch deliver","profile":"none"`)) ||
		!bytes.Contains(log, []byte(`"count":2`)) || bytes.Contains(log, []byte("acme")) || bytes.Contains(log, []byte("private_")) {
		t.Fatal("unsafe or missing batch delivery audit record", err)
	}
}

func TestBatchDeliverRetry(t *testing.T) {
	dir := testutil.RealTempDir(t)
	reports := clientThemes(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Connections[1].Env = "BATCH_DELIVERY_MISSING"
	cfg.Connections[1].Production = true
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BATCH_DELIVERY_MISSING", "")
	const query = "SELECT id, '111' AS email, '222' AS tag, {{note:text}} AS note FROM orders"
	saveReportSQL(t, "orders", query)
	base := []string{"batch", "deliver", "orders", "--target=acme/prod", "--target=beta/prod", "--allow-production",
		"--output-dir", dir, "--output-format=html", "--mask=note", "--json"}
	args := append(slices.Clone(base), "--param=note=private_value", "--require-mask=3")
	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test", args, nil, &stdout, &stderr)
	if code != 1 || !json.Valid(stderr.Bytes()) {
		t.Fatal(code, stdout.String(), stderr.String())
	}
	first := batchReceipt(t, stdout.String())
	if first.Succeeded != 1 || first.Failed != 1 || first.Targets[1].Stage != "profile" || first.Targets[0].Delivery == nil {
		t.Fatal(stdout.String())
	}
	saved := make(map[string][]byte)
	for _, path := range []string{first.Manifest, first.Targets[0].ReceiptPath, first.Targets[0].Delivery.ZIP} {
		data, err := os.ReadFile(path)
		if err != nil || bytes.Contains(data, []byte("private_value")) {
			t.Fatal("missing delivery or exposed binding", err)
		}
		saved[path] = data
	}
	retry := append(slices.Clone(args), "--retry-failed", first.Manifest)
	for _, change := range []struct{ from, to string }{
		{"note=private_value", "note=private_other"}, {"--require-mask=3", "--require-mask=2"},
		{"--target=beta/prod", "--target=plain"}, {"--allow-production", "--allow-production=false"},
		{"--mask=note", "--mask=email"}, {"--output-format=html", "--output-format=csv"},
	} {
		invalid := slices.Clone(retry)
		for i := range invalid {
			invalid[i] = strings.Replace(invalid[i], change.from, change.to, 1)
		}
		run(t, "", 2, invalid...)
	}
	run(t, "", 2, append(retry, "--limit=10")...)
	other := append(slices.Clone(base), "--param=note=private_value", "--require-complete", "--retry-failed", first.Manifest)
	other[1] = "report"
	run(t, "", 2, other...)
	saveReportSQL(t, "orders", query+" WHERE id < 10")
	run(t, "", 2, retry...)
	saveReportSQL(t, "orders", query)
	masks := cfg.Connections[1].ReportMasks
	cfg.Connections[1].ReportMasks = cfg.Connections[0].ReportMasks
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	run(t, "", 2, retry...)
	cfg.Connections[1].ReportMasks = masks
	cfg.Connections[1].Env = "MASK_TEST_URL"
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	run(t, "", 2, retry...)
	cfg.Connections[1].Env = "BATCH_DELIVERY_MISSING"
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	theme := filepath.Join(reports, "us.json")
	raw, err := os.ReadFile(theme)
	if err != nil || os.WriteFile(theme, []byte(`{"version":1,"brand":"Changed"}`), 0600) != nil {
		t.Fatal("cannot replace theme fixture", err)
	}
	run(t, "", 2, append(retry, "--dry-run")...)
	if err := os.WriteFile(theme, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(reports, "br.json")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MASK_TEST_URL", "")
	t.Setenv("BATCH_DELIVERY_MISSING", db.DemoDSN)
	plan, _ := run(t, "", 0, append(retry, "--dry-run")...)
	if !strings.Contains(plan, `"status":"skipped"`) || !strings.Contains(plan, `"status":"planned"`) {
		t.Fatal(plan)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("invalid retries or planning wrote files", entries, err)
	}
	out, _ := run(t, "", 0, retry...)
	next := batchReceipt(t, out)
	if next.Manifest == first.Manifest || next.Targets[0].Status != "skipped" || next.Targets[0].Delivery != nil ||
		next.Succeeded != 1 || next.Targets[1].Delivery == nil || !next.Targets[1].Delivery.Verified ||
		filepath.Dir(filepath.Dir(next.Targets[1].Delivery.ZIP)) != filepath.Dir(next.Manifest) {
		t.Fatal(out)
	}
	for path, old := range saved {
		if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, old) {
			t.Fatal("retry changed completed files", err)
		}
	}
	run(t, "", 2, append(args, "--retry-failed", next.Manifest)...)
	key := filepath.Join(filepath.Dir(reports), "batch-deliver.key")
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	run(t, "", 2, retry...)
	if _, err := os.Stat(key); !os.IsNotExist(err) {
		t.Fatal("retry silently recreated the missing key", err)
	}
}

func TestBatchDeliverCancellation(t *testing.T) {
	isolatedCLI(t)
	names := []string{"first", "active", "queued"}
	var calls [3]int
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	args := []string{"batch", "deliver", "sales", "--output-dir", testutil.RealTempDir(t), "--output-format=csv", "--mask=secret", "--json"}
	for i, name := range names {
		key := t.Name() + name
		schemaFile(t, name, fmt.Sprintf("CREATE TABLE fixture(marker TEXT); INSERT INTO fixture VALUES ('%s')", key))
		args = append(args, "--target", name)
		reportFaults.Store(key, func() error {
			calls[i]++
			if i == 1 && calls[i] == 1 {
				cancel()
			}
			return nil
		})
		defer reportFaults.Delete(key)
	}
	saveReportSQL(t, "sales", "SELECT marker, lazydb_report_fault(marker) AS secret FROM fixture")
	var stdout, stderr bytes.Buffer
	if code := Run(ctx, "test", args, nil, &stdout, &stderr); code != 1 || calls != [3]int{1, 1, 0} {
		t.Fatal(code, calls, stderr.String())
	}
	checkErrorCode(t, stderr.String(), "cancelled", "stop")
	got := batchReceipt(t, stdout.String())
	if got.Succeeded != 1 || got.Failed != 2 || got.Targets[0].Delivery == nil ||
		got.Targets[1].Status != "cancelled" || got.Targets[1].Stage != "export" ||
		got.Targets[2].Status != "cancelled" || got.Targets[2].Stage != "queued" {
		t.Fatal(stdout.String())
	}
	if entries, err := os.ReadDir(filepath.Dir(got.Manifest)); err != nil || len(entries) != 2 || entries[1].Name() != "target-001" {
		t.Fatal("cancelled delivery left files", entries, err)
	}
	out, _ := run(t, "", 0, append(args, "--retry-failed", got.Manifest)...)
	next := batchReceipt(t, out)
	if calls != [3]int{1, 2, 1} || next.Succeeded != 2 || next.Targets[0].Status != "skipped" ||
		next.Targets[1].Delivery == nil || next.Targets[2].Delivery == nil {
		t.Fatal("retry ran the wrong jobs", calls, out)
	}
}

func TestBatchDeliverRejectsPartialOrUnverified(t *testing.T) {
	reportMaskProfiles(t)
	saveReportSQL(t, "orders", "SELECT id, 'private' AS email FROM orders")
	for _, tc := range []struct{ flag, code string }{
		{"--limit=1", "export_incomplete"}, {"--require-mask=0", "export_unverified"},
	} {
		args := []string{"batch", "deliver", "orders", "--clients=acme", "--output-dir", testutil.RealTempDir(t), "--output-format=csv", tc.flag, "--json"}
		var out, stderr bytes.Buffer
		if code := Run(t.Context(), "test", args, nil, &out, &stderr); code != 1 {
			t.Fatal(code, out.String(), stderr.String())
		}
		r := batchReceipt(t, out.String())
		if entries, err := os.ReadDir(filepath.Dir(r.Manifest)); err != nil || len(entries) != 1 ||
			string(r.Targets[0].ErrorCode) != tc.code || r.Targets[0].batchOutput != (batchOutput{}) {
			t.Fatal("did not discard failed delivery", entries, err, out.String())
		}
	}
}
