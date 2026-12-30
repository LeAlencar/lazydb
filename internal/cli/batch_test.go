package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lealencar/lazydb/internal/audit"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
)

func batchReceipt(t *testing.T, out string) batchResult {
	t.Helper()
	var got batchResult
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Targets) == 0 {
		t.Fatal(err, out)
	}
	if !got.DryRun {
		m, err := readBatchManifest(got.Manifest)
		if err != nil {
			t.Fatal(err)
		}
		saved, _ := json.Marshal(m.batchResult)
		if !bytes.Equal(saved, bytes.TrimSpace([]byte(out))) {
			t.Fatal("manifest differs from receipt")
		}
	}
	return got
}

func TestBatchPlanAndGuards(t *testing.T) {
	reportMaskProfiles(t)
	saveReportSQL(t, "orders", "SELECT {{day:date}} AS email, 'private_row' AS tag")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Connections[1].Production = true
	cfg.Clients[0].Aliases["alias"] = "reader"
	cfg.Connections = append(cfg.Connections, config.Connection{Name: "offline", Env: "PRIVATE_MISSING_URL"})
	cfg.Clients = append(cfg.Clients, config.Client{Name: "many", Profiles: []string{"plain", "offline"}})
	// A dangling saved name must not resolve via another client's alias.
	cfg.Clients = append(cfg.Clients, config.Client{Name: "missing", Profiles: []string{"acme/prod"}})
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	t.Setenv("PRIVATE_MISSING_URL", "")
	dir := t.TempDir()
	base := []string{"batch", "report", "orders", "--output-dir", dir, "--output-format", "csv", "--json"}
	params := []string{"--param", "day=2026-02-28"}
	for _, invalid := range [][]string{
		{}, {"--target", ""}, {"--target", "private_missing"}, {"--target", "reader", "--target", "private_missing"},
		{"--clients", "many"}, {"--clients", "missing"}, {"--clients", "acme,"}, {"--clients", "acme,acme"},
		{"--clients", "beta"}, {"--clients", "beta", "--allow-production"}, {"--target", "beta/prod"},
		{"--target", "second", "--allow-production=false"}, {"--target", "acme/prod", "--target", "acme/alias"},
		{"--clients", "acme", "--target", "reader"}, {"--target", "reader", "--target", "acme/prod"},
		{"--clients", "acme", "--conn", "reader"}, {"--clients", "acme", "--demo"}, {"--target", "reader", "--file", "-"},
		{"--target", "reader", "--concurrency", "0"}, {"--target", "reader", "--concurrency", "9"},
		{"--target", "reader", "--timeout", "2h"}, {"--target", "reader", "--timeout", "0s"},
		{"--target", "reader", "--format", "table"}, {"--target", "reader", "--output-format", "csv"},
		{"--target", "reader", "--mask", ""}, {"--target", "reader", "--limit", "0"},
		{"--target", "reader", "--retry-failed", "-"}, {"--target", "reader", "--csv", "private.csv"},
		{"--target", "reader", "--param", "day=private_value"}, {"--target", "reader", "--output-dir", dir},
	} {
		_, msg := run(t, "private_stdin", 2, slices.Concat(base, params, invalid)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	run(t, "", 2, append(base, "--target", "reader", "--param", "day=2026-02-29")...)
	run(t, "", 2, "batch", "report", "orders", "--target", "reader", "--output-dir", dir, "--param", "day=2026-02-28")
	run(t, "", 2, "report", "run", "orders", "--target", "reader", "--output-dir", dir, "--output-format", "csv", "--param", "day=2026-02-28")
	t.Setenv(audit.Environment, filepath.Join(dir, "audit"))
	dry := slices.Concat(base, params, []string{"--dry-run", "--clients", "acme", "--target", "beta/prod", "--allow-production", "--target", "offline", "--mask", "tag"})
	out, _ := run(t, "", 0, dry...)
	plan := batchReceipt(t, out)
	if !plan.DryRun || plan.Manifest != "" || plan.Concurrency != 1 || plan.Timeout != "15s" || plan.ParameterCount != 1 ||
		len(plan.Targets) != 3 || !plan.Targets[1].Production || plan.Targets[1].Profile != "second" ||
		plan.Targets[0].MaskCount != 2 || plan.Targets[2].MaskCount != 1 || plan.Targets[2].Status != "planned" ||
		strings.Contains(out, "2026-02") || strings.Contains(out, "private") || strings.Contains(out, "email") {
		t.Fatal(out)
	}
	run(t, "", 2, append(base, "--target", "reader", "--param", "--dry-run")...)
	run(t, "", 2, append(base, "--concurrency=private", "--dry-run")...)
	cfg.Connections = append(cfg.Connections, cfg.Connections[0])
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	run(t, "", 2, dry...)
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("unexpected outputs or audit records", entries, err)
	}
}

func TestBatchPresetIsolation(t *testing.T) {
	isolatedCLI(t)
	const fixture = "CREATE TABLE orders(region TEXT); INSERT INTO orders VALUES ('%s'),('extra');"
	t.Setenv("PRIVATE_NORTH_URL", config.SQLiteDSN(schemaFile(t, "north", fmt.Sprintf(fixture, "NorthOnly"))))
	t.Setenv("PRIVATE_SOUTH_URL", config.SQLiteDSN(schemaFile(t, "south", fmt.Sprintf(fixture, "SouthOnly"))))
	var cfg config.Config
	if err := json.Unmarshal([]byte(`{"connections":[
		{"name":"../reader","env":"PRIVATE_NORTH_URL","required_report_masks":{"orders":["email"]}},
		{"name":"sales/b","env":"PRIVATE_SOUTH_URL","required_report_masks":{"orders":["phone"]}}],
		"clients":[{"name":"../north","profiles":["../reader"],"aliases":{"sales":"../reader"}},{"name":"south","profiles":["sales/b"]}]}`), &cfg); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(&cfg); err != nil {
		t.Fatal(err)
	}
	reports := saveReportSQL(t, "orders", `SELECT region, 'mail-value' AS email, 'phone-value' AS phone,
		{{note:text}} AS label, {{month:month}} AS period FROM orders ORDER BY rowid`)
	savePreset(t, reports, "monthly", reviewPreset+"theme = 'brand.json'\n")
	if err := os.WriteFile(filepath.Join(reports, "brand.json"), []byte(`{"version":1,"title":"Reviewed brand"}`), 0600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	args := []string{"batch", "report", "--preset", "monthly", "--target", "../north/sales", "--target", "sales/b",
		"--concurrency", "2", "--limit", "1", "--output-dir", dir, "--mask", "period", "--param", "month=2026-07", "--json"}
	run(t, "", 2, append(args, "--output-format", "csv")...)
	run(t, "", 2, append(args, "--report-theme", "other.json")...)
	out, _ := run(t, "", 0, args...)
	got := batchReceipt(t, out)
	if got.Succeeded != 2 || got.Failed != 0 || got.Targets[0].Profile != "../reader" || got.Targets[1].Profile != "sales/b" ||
		got.Preset != "monthly" || got.Report != "orders" || !slices.Equal(got.Formats, []string{"csv", "html"}) {
		t.Fatal(out)
	}
	private := func(path string, mode os.FileMode) {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != mode {
			t.Fatal(path, info, err)
		}
	}
	private(got.Manifest, 0600)
	root := filepath.Dir(got.Manifest)
	private(root, 0700)
	manifest, err := os.ReadFile(got.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"2026-07", "unlisted_value", "PRIVATE_", "sqlite:", "SELECT", "phone", "email", "NorthOnly", "SouthOnly"} {
		if bytes.Contains(manifest, []byte(value)) || strings.Contains(out, value) {
			t.Fatalf("unexpected %q in metadata", value)
		}
	}
	for i, item := range got.Targets {
		s := item.Receipt
		if s == nil || len(s.Files) != 2 || s.RowCount != 1 || !s.Truncated || s.Metadata.Completeness != "incomplete" ||
			!slices.Equal(s.Metadata.MaskedColumns, []int{i + 1, 3, 4}) || item.MaskCount != 3 {
			t.Fatal(out)
		}
		expected := []string{"NorthOnly", "SouthOnly"}
		hidden := []string{"mail-value", "phone-value"}
		for _, path := range s.Files {
			private(filepath.Dir(path), 0700)
			private(path, 0600)
			if filepath.Dir(filepath.Dir(path)) != root || !strings.HasPrefix(filepath.Base(path), "orders-") {
				t.Fatal("unsafe path", path)
			}
			data, err := os.ReadFile(path)
			if err != nil || !bytes.Contains(data, []byte(expected[i])) || bytes.Contains(data, []byte(expected[1-i])) ||
				bytes.Contains(data, []byte(hidden[i])) || !bytes.Contains(data, []byte(hidden[1-i])) ||
				bytes.Contains(data, []byte("unlisted_value")) || bytes.Contains(data, []byte("2026-07")) ||
				bytes.Count(data, []byte("[REDACTED]")) != 3 || filepath.Ext(path) == ".html" && !bytes.Contains(data, []byte("Reviewed brand")) {
				t.Fatal("wrong per-client rows, masks or theme", path, err)
			}
		}
	}
	if filepath.Dir(got.Targets[0].Receipt.Files[0]) == filepath.Dir(got.Targets[1].Receipt.Files[0]) {
		t.Fatal("shared target directory")
	}
}

func TestBatchRetry(t *testing.T) {
	reportMaskProfiles(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Connections[0].Env = "PRIVATE_FIRST_URL"
	cfg.Connections[1].Env = "PRIVATE_SECOND_URL"
	cfg.Connections[1].Production = true
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PRIVATE_FIRST_URL", db.DemoDSN)
	t.Setenv("PRIVATE_SECOND_URL", "sqlite:/invalid?private_password")
	saveReportSQL(t, "orders", "SELECT id, {{note:text}} AS email, status AS tag FROM orders")
	dir := t.TempDir()
	base := []string{"batch", "report", "orders", "--output-dir", dir, "--output-format", "csv", "--output-format", "html", "--param", "note=private_value", "--json"}
	selection := []string{"--target", "beta/prod", "--target", "acme/prod", "--allow-production"}
	args := slices.Concat(base, selection, []string{"--mask", "email"})
	var out, stderr bytes.Buffer
	if code := Run(t.Context(), "test", args, nil, &out, &stderr); code != 1 || !json.Valid(stderr.Bytes()) {
		t.Fatal(code, out.String(), stderr.String())
	}
	got := batchReceipt(t, out.String())
	if got.Failed != 1 || got.Succeeded != 1 || got.Targets[0].Stage != "connect" || got.Targets[0].Receipt != nil ||
		got.Targets[1].Status != "succeeded" || got.Targets[1].Receipt.Metadata.Completeness != "complete" {
		t.Fatal(out.String())
	}
	old, err := os.ReadFile(got.Manifest)
	if err != nil || strings.Contains(out.String()+stderr.String()+string(old), "private_") {
		t.Fatal("private input in batch metadata", err)
	}
	retry := []string{"--retry-failed", got.Manifest}
	run(t, "", 2, slices.Concat(base, selection, retry)...)
	run(t, "", 2, slices.Concat(args, retry, []string{"--limit", "1"})...)
	run(t, "", 2, slices.Concat(base, retry, []string{"--target", "second", "--mask", "email"})...)
	run(t, "", 2, slices.Concat(args, retry, []string{"--target", "plain"})...)
	run(t, "", 2, slices.Concat(base, retry, []string{"--target", "reader", "--mask", "email"})...)
	run(t, "", 2, slices.Concat(base, retry, []string{"--target", "second", "--allow-production", "--mask", "tag"})...)
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("invalid retry created outputs", entries, err)
	}
	// The successful profile can no longer connect. A retry must skip it
	// even if selected by its saved name instead of the original alias.
	t.Setenv("PRIVATE_FIRST_URL", "")
	t.Setenv("PRIVATE_SECOND_URL", db.DemoDSN)
	again := slices.Concat(base, retry, []string{"--target", "reader", "--target", "second", "--allow-production", "--mask", "email"})
	plan, _ := run(t, "", 0, append(again, "--dry-run")...)
	if !strings.Contains(plan, `"status":"skipped"`) || !strings.Contains(plan, `"status":"planned"`) {
		t.Fatal(plan)
	}
	txt, _ := run(t, "", 0, again...)
	next := batchReceipt(t, txt)
	if next.Manifest == got.Manifest || next.Succeeded != 1 || next.Failed != 0 || next.Targets[0].Status != "skipped" ||
		next.Targets[0].Receipt != nil || next.Targets[1].Receipt.RowCount != 7 ||
		!slices.Equal(next.Targets[1].Receipt.Metadata.MaskedColumns, []int{1, 2}) {
		t.Fatal(txt)
	}
	for _, path := range got.Targets[1].Receipt.Files {
		if data, err := os.ReadFile(path); err != nil || len(data) == 0 || bytes.Contains(data, []byte("private_")) {
			t.Fatal(path, err)
		}
	}
	if now, err := os.ReadFile(got.Manifest); err != nil || !bytes.Equal(old, now) {
		t.Fatal("retry modified the original manifest", err)
	}
	run(t, "", 2, append(args, "--retry-failed", next.Manifest)...)
	path := filepath.Join(t.TempDir(), "invalid.json")
	for _, raw := range [][]byte{
		bytes.Replace(old, []byte(`"status":"succeeded"`), []byte(`"status":"succeeded","status":"failed"`), 1),
		[]byte(`{"version":2}`), append(slices.Clone(old), '!'),
	} {
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		run(t, "", 2, append(args, "--retry-failed", path)...)
	}
	cfg.Clients[1].Name = "reassigned"
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	run(t, "", 2, again...)
}

func TestBatchScheduling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := batchResult{Concurrency: 2, Targets: make([]batchItem, 5)}
		for i := range r.Targets {
			r.Targets[i].Status = "planned"
		}
		start := time.Now()
		r.run(t.Context(), time.Second, func(ctx context.Context, i int) (batchOutput, string, error) {
			if i == 0 {
				<-ctx.Done()
				return batchOutput{}, "export", ctx.Err()
			}
			time.Sleep(time.Second / 2)
			return batchOutput{Receipt: &export.Summary{RowCount: i}}, "", ctx.Err()
		})
		if elapsed := time.Since(start); elapsed != 1500*time.Millisecond || r.Failed != 1 || r.Succeeded != 4 ||
			r.Targets[0].ErrorCode != "timeout" || r.Targets[4].Receipt.RowCount != 4 {
			t.Fatal(elapsed, r)
		}
	})
}

func TestBatchCancellationCleansActiveExport(t *testing.T) {
	isolatedCLI(t)
	t.Setenv(audit.Environment, "")
	clients := []string{"north", "east", "south", "west"}
	for _, name := range clients {
		schemaFile(t, name+"-dev", fmt.Sprintf("CREATE TABLE fixture(marker TEXT); INSERT INTO fixture VALUES ('%s-only')", name))
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range clients {
		cfg.Clients = append(cfg.Clients, config.Client{Name: name, Profiles: []string{name + "-dev"}})
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	saveReportSQL(t, "series", `WITH RECURSIVE seq(n) AS (
		VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n < 300
	) SELECT n, marker, CASE WHEN n=257 THEN lazydb_report_fault(marker)
		ELSE 'private_value' END AS secret FROM seq CROSS JOIN fixture`)
	dir := t.TempDir()
	args := []string{"batch", "report", "series", "--clients", strings.Join(clients, ","), "--concurrency", "1",
		"--output-dir", dir, "--output-format", "csv", "--output-format", "html", "--mask", "secret", "--json"}
	checkRows := func(path, client string, count int) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil || bytes.Count(data, []byte(client+"-only")) != count ||
			bytes.Count(data, []byte("[REDACTED]")) != count || bytes.Contains(data, []byte("private_")) {
			t.Errorf("wrong client, mask or row count in %s: %v", path, err)
		}
		return data
	}
	filesFor := func(i int) []string {
		t.Helper()
		files, err := filepath.Glob(filepath.Join(dir, "batch-*", fmt.Sprintf("target-%03d", i+1), "*"))
		if err != nil || len(files) != 2 {
			t.Errorf("expected CSV and HTML for %s: %v", clients[i], err)
		}
		return files
	}

	// A single worker visits clients in order. SQLite asks for row 257
	// only after both writers have flushed the first batch for this client.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls [4]int
	saved := make(map[string][]byte)
	for i, client := range clients {
		key := client + "-only"
		reportFaults.Store(key, func() error {
			calls[i]++
			if calls[i] != 1 || client != "east" && client != "south" {
				return nil
			}
			for _, path := range filesFor(i) {
				checkRows(path, client, 256)
			}
			if client == "east" {
				// Snapshot the first success before either interruption.
				for _, path := range filesFor(0) {
					saved[path] = checkRows(path, clients[0], 300)
				}
				return errors.New("private_value password=private_password")
			}
			cancel()
			return nil
		})
		defer reportFaults.Delete(key)
	}

	var out, stderr bytes.Buffer
	if code := Run(ctx, "test", args, nil, &out, &stderr); code != 1 || calls != [4]int{1, 1, 1, 0} {
		t.Fatal("unexpected interrupted batch status or executions", code, calls)
	}
	checkErrorCode(t, stderr.String(), "cancelled", "stop")
	got := batchReceipt(t, out.String())
	if got.Succeeded != 1 || got.Failed != 3 || len(got.Targets) != 4 {
		t.Fatal("wrong interrupted batch counts")
	}
	for i, want := range []struct{ status, stage, code string }{
		{"succeeded", "", ""}, {"failed", "export", "operation_failed"},
		{"cancelled", "export", "cancelled"}, {"cancelled", "queued", "cancelled"},
	} {
		item := got.Targets[i]
		if item.Client != clients[i] || item.Profile != clients[i]+"-dev" || item.Status != want.status ||
			item.Stage != want.stage || string(item.ErrorCode) != want.code || (item.Receipt != nil) != (i == 0) {
			t.Fatalf("wrong receipt for %s: %+v", clients[i], item)
		}
	}
	entries, err := os.ReadDir(filepath.Dir(got.Manifest))
	if err != nil || len(entries) != 2 || entries[0].Name() != "manifest.json" || entries[1].Name() != "target-001" {
		t.Fatal("left incomplete export", entries, err)
	}
	checkReportFilesClosed(t, dir)
	original, err := os.ReadFile(got.Manifest)
	if err != nil || strings.Contains(out.String()+stderr.String()+string(original), "private_") {
		t.Fatal("missing manifest or sensitive data in batch diagnostics", err)
	}
	saved[got.Manifest] = original
	checkComplete := func(result batchResult, i int) {
		t.Helper()
		item, client := result.Targets[i], clients[i]
		s := item.Receipt
		if item.Client != client || item.Profile != client+"-dev" || item.Status != "succeeded" || item.ErrorCode != "" || item.Stage != "" || s == nil ||
			s.RowCount != 300 || s.Truncated || s.Metadata.Completeness != "complete" ||
			!slices.Equal(s.Metadata.MaskedColumns, []int{2}) || len(s.Files) != 2 {
			t.Fatal("wrong completion receipt for", client)
		}
		wantDir := filepath.Join(filepath.Dir(result.Manifest), fmt.Sprintf("target-%03d", i+1))
		for _, path := range s.Files {
			if filepath.Dir(path) != wantDir {
				t.Fatal("receipt points outside the target directory", path)
			}
			checkRows(path, client, 300)
		}
	}
	checkComplete(got, 0)
	retry, _ := run(t, "", 0, append(args, "--retry-failed", got.Manifest)...)
	next := batchReceipt(t, retry)
	if calls != [4]int{1, 2, 2, 1} || filepath.Dir(next.Manifest) == filepath.Dir(got.Manifest) || next.Succeeded != 3 || next.Failed != 0 ||
		len(next.Targets) != 4 || next.Targets[0].Status != "skipped" || next.Targets[0].Receipt != nil || strings.Contains(retry, "private_") {
		t.Fatal("retry did not isolate failed and cancelled targets", calls)
	}
	for path, before := range saved {
		if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
			t.Fatal("interruption or retry changed a completed file or manifest", path, err)
		}
	}
	for i := 1; i < len(clients); i++ {
		checkComplete(next, i)
	}
	checkReportFilesClosed(t, dir)
}

func TestBatchReadOnlyAndTimeout(t *testing.T) {
	isolatedCLI(t)
	schemaFile(t, "reader", "CREATE TABLE orders(id INT); INSERT INTO orders VALUES (1)")
	dir := t.TempDir()
	args := []string{"batch", "report", "orders", "--target", "reader", "--output-dir", dir, "--output-format", "csv"}
	for _, tc := range []struct {
		statement string
		want      string
		flags     []string
	}{
		{"DELETE FROM orders RETURNING id", "export", nil},
		{"SELECT id FROM orders", "timeout", []string{"--timeout", "1ns"}},
	} {
		saveReportSQL(t, "orders", tc.statement)
		var out, stderr bytes.Buffer
		code := Run(t.Context(), "test", slices.Concat(args, tc.flags), nil, &out, &stderr)
		if code != 1 || !strings.Contains(out.String(), tc.want) || !json.Valid(stderr.Bytes()) {
			t.Fatal(code, out.String(), stderr.String())
		}
		got := batchReceipt(t, out.String())
		if entries, err := os.ReadDir(filepath.Dir(got.Manifest)); err != nil || got.Failed != 1 || len(entries) != 1 || entries[0].Name() != "manifest.json" {
			t.Fatal("unexpected files for a failed batch", entries, err)
		}
	}
	t.Setenv(audit.Environment, filepath.Join(t.TempDir(), "audit"))
	out, _ := run(t, "", 0, append(args, "--format", "table")...)
	if !strings.Contains(out, "reader · succeeded") || !strings.Contains(out, "1 row") || !strings.Contains(out, "manifest.json") {
		t.Fatal(out)
	}
	raw, err := os.ReadFile(filepath.Join(os.Getenv(audit.Environment), "audit.jsonl"))
	if err != nil || !bytes.Contains(raw, []byte(`"action":"batch report","profile":"none"`)) ||
		!bytes.Contains(raw, []byte(`"count":1`)) || bytes.Contains(raw, []byte("reader")) {
		t.Fatal("unsafe or missing batch audit event", err)
	}
}
