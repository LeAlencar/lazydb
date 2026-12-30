package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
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

func readPackageZIP(t *testing.T, out string) (export.PackageReceipt, map[string]string) {
	t.Helper()
	checkHelpSchema(t, readCommandHelp(t, "report package").Forms[0].Result, out, true)
	var r export.PackageReceipt
	if err := json.Unmarshal([]byte(out), &r); err != nil || !r.Verified || !r.Complete || r.SharedSnapshot || r.ReadTiming != export.PackageTiming || r.Version != 1 {
		t.Fatal("wrong receipt", err, out)
	}
	raw, err := os.ReadFile(r.ZIP)
	if err != nil || r.SizeBytes != int64(len(raw)) || r.SHA256 != fmt.Sprintf("%x", sha256.Sum256(raw)) {
		t.Fatal("wrong ZIP digest", err)
	}
	if info, err := os.Stat(r.ZIP); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("public package", err)
	}
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(reader.File) != len(r.Sections)+2 {
		t.Fatal("wrong entry count", err)
	}
	files := make(map[string]string)
	for i, entry := range reader.File {
		src, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(src)
		src.Close()
		if err != nil || entry.Mode().Perm() != 0600 {
			t.Fatal(entry.Name, err)
		}
		files[entry.Name] = string(data)
		if i == len(r.Sections)+1 {
			declaration, err := json.Marshal(r.PackageInventory)
			if err != nil || entry.Name != "inventory.json" || string(declaration)+"\n" != string(data) {
				t.Fatal("inventory differs from receipt", err)
			}
			continue
		}
		f := r.Overview
		if i < len(r.Sections) {
			s := r.Sections[i]
			f = s.File
			if s.Truncated || s.Metadata.OutputTruncated || s.Metadata.Scope != "query_result" || s.Metadata.Completeness != "complete" ||
				f.Name != fmt.Sprintf("section-%02d.csv", i+1) {
				t.Fatal("incomplete section", s)
			}
		}
		if entry.Name != f.Name || f.SizeBytes != int64(len(data)) || f.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) {
			t.Fatal("entry differs from inventory", entry.Name)
		}
	}
	return r, files
}

func TestReportPackageMixedSections(t *testing.T) {
	dir := clientThemes(t)
	t.Chdir(testutil.RealTempDir(t))
	logDir := filepath.Join(t.TempDir(), "audit")
	t.Setenv(audit.Environment, logDir)
	saveReportSQL(t, "private_kpi", "SELECT COUNT(*) AS orders FROM orders WHERE id >= {{min:int}}")
	saveReportSQL(t, "orders", fmt.Sprintf("SELECT '<script>&São' AS city, '12345.6' AS total, lazydb_report_fault('%s') AS email, {{note:text}} AS tag WHERE {{min:int}}=1", t.Name()))
	saveReportSQL(t, "private_empty", "SELECT id, status FROM orders WHERE 0")
	layout := writeLayout(t, `{"version":1,"title":"R&D <orders>","sections":[
		{"id":"kpi","name":"Orders","report":"private_kpi","metric":true,"limit":1},
		{"id":"values","name":"Revenue <USD>","report":"orders","limit":2,"mask":["tag"],"chart":{"kind":"bar","x":"city","y":"total","unit":"<unit>"}},
		{"id":"empty","name":"No rows","report":"private_empty","limit":1,"mask":["status"]}]}`)
	calls := 0
	reportFaults.Store(t.Name(), func() error { calls++; return nil })
	defer reportFaults.Delete(t.Name())
	args := []string{"report", "package", "-f", layout, "--conn=acme/prod", "--param=min=1", "--param=note=private_note", "--json"}
	out, _ := run(t, "", 0, append(args, "--zip=private.zip")...)
	r, files := readPackageZIP(t, out)
	if calls != 1 || len(r.Sections) != 3 || r.Sections[0].ID != "kpi" || r.Sections[1].ID != "values" || r.Sections[2].ID != "empty" ||
		r.Sections[2].RowCount != 0 || !slices.Equal(r.Sections[1].Metadata.MaskedColumns, []int{2, 3}) ||
		!slices.Equal(r.Sections[2].Metadata.MaskedColumns, []int{1}) {
		t.Fatal("wrong section order or masks", calls, out)
	}
	if files["section-01.csv"] != "\"orders\"\n\"7\"\n" || files["section-03.csv"] != "\"id\",\"status\"\n" ||
		!strings.Contains(files["section-02.csv"], `"<script>&São","12345.6","[REDACTED]","[REDACTED]"`) {
		t.Fatal("wrong data")
	}
	html := files["overview.html"]
	for _, want := range []string{"Mar &amp; Sol", "R&amp;D &lt;orders&gt;", "Revenue &lt;USD&gt;", "&lt;script&gt;&amp;São", "&lt;unit&gt;", "R$ 12.345,60", "lang=\"pt-BR\"", "data:image/png;base64,", "default-src 'none'", "<svg", "panel metric", "0 rows", "separate read-only queries", "[REDACTED]"} {
		if !strings.Contains(html, want) {
			t.Fatal("missing", want)
		}
	}
	if strings.Contains(html, "<script>") || strings.Contains(html, "https://") || strings.Count(html, "<table ") != 3 || strings.Count(html, "[REDACTED]") != 2 {
		t.Fatal("unsafe or incomplete overview")
	}
	for _, body := range files {
		for _, bad := range []string{"private", "acme/prod", "reader", "MASK_TEST_URL", "SELECT", "lazydb_report_fault", dir} {
			if strings.Contains(body, bad) {
				t.Fatal("unexpected private detail", bad)
			}
		}
	}
	log, err := os.ReadFile(filepath.Join(logDir, "audit.jsonl"))
	if err != nil || !bytes.Contains(log, []byte(`"action":"report package","profile":"profile:`)) || !bytes.Contains(log, []byte(`"count":2,"truncated":false`)) || bytes.Contains(log, []byte("private")) {
		t.Fatal("unsafe audit", err, string(log))
	}
	out, _ = run(t, "", 0, append(args, "--report-theme", filepath.Join(dir, "override.json"), "--zip=override.zip")...)
	_, files = readPackageZIP(t, out)
	if !strings.Contains(files["overview.html"], "Flag brand") || strings.Contains(files["overview.html"], "Mar &amp; Sol") {
		t.Fatal("ignored explicit theme")
	}
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 2 {
		t.Fatal("leftover staging", entries, err)
	}
}

func TestReportPackagePlanIsolation(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(testutil.RealTempDir(t))
	saveReportSQL(t, "one", "SELECT {{n:int}} AS n")
	saveReportSQL(t, "two", "SELECT {{n:text}} AS n")
	logDir := filepath.Join(t.TempDir(), "audit")
	t.Setenv(audit.Environment, logDir)
	const section = `{"id":"first","name":"First","report":"one","limit":2}`
	const next = `{"id":"later","name":"Later","report":"one","limit":2}`
	frame := func(items string) string { return `{"version":1,"title":"Package","sections":[` + items + `]}` }
	args := []string{"report", "package", "--conn=private_missing", "--zip=missing/private.zip", "--dry-run", "--param=n=12345", "-f"}
	out, _ := run(t, "", 0, append(args, writeLayout(t, frame(section+","+next)))...)
	if strings.Contains(out, "private") || strings.Contains(out, "12345") || !strings.Contains(out, "client_report_theme") {
		t.Fatal(out)
	}
	human, _ := run(t, "", 0, append(args, writeLayout(t, frame(section)), "--format=table")...)
	if !strings.Contains(human, "Offline package plan") || strings.Contains(human, "private") || strings.Contains(human, "12345") {
		t.Fatal(human)
	}
	for _, body := range []string{
		frame(""), frame(section + "," + strings.Replace(next, "later", "FIRST", 1)),
		frame(section + "," + strings.Replace(next, `"one"`, `"two"`, 1)),
		frame(strings.Replace(section, `"one"`, `"beta/one"`, 1)),
		frame(strings.Replace(section, `"id"`, `"profile":"other","id"`, 1)),
		frame(strings.Replace(section, `"id"`, `"id":"ignored","id"`, 1)),
		frame(strings.Replace(section, `"id"`, `"ID"`, 1)),
		frame(strings.Replace(section, "first", "../other", 1)), frame(strings.Replace(section, "2", "501", 1)),
		frame(strings.Replace(section, `"limit":2`, `"limit":2,"metric":true`, 1)),
		frame(strings.Repeat(section+",", maxSections) + next),
		strings.Replace(frame(section), `"version":1`, `"version":2`, 1),
		strings.Replace(frame(section), `"title"`, `"conn":"other","title"`, 1),
		frame(section) + "{}", strings.Repeat(" ", maxLayoutBytes+1),
	} {
		_, msg := run(t, "", 2, append(args, writeLayout(t, body))...)
		if strings.Contains(msg, "private") || strings.Contains(msg, "12345") {
			t.Fatal(msg)
		}
	}
	if _, err := os.Stat(logDir); !os.IsNotExist(err) {
		t.Fatal("plan wrote an audit event")
	}
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
		t.Fatal("offline side effects", entries, err)
	}
}

func TestReportPackageLaterFailure(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(testutil.RealTempDir(t))
	saveReportSQL(t, "start", fmt.Sprintf("SELECT lazydb_report_fault('%s') AS extra", t.Name()))
	layout := writeLayout(t, `{"version":1,"title":"Package","sections":[{"id":"one","name":"First","report":"start","limit":1},{"id":"two","name":"Later","report":"orders","limit":1}]}`)
	args := []string{"report", "package", "--conn=reader", "-f", layout, "--zip=package.zip", "--json"}
	calls := 0
	reportFaults.Store(t.Name(), func() error { calls++; return nil })
	defer reportFaults.Delete(t.Name())
	for i, tc := range []struct{ sql, code string }{
		{"SELECT * FROM private_missing", "operation_failed"},
		{"SELECT 1 AS id WHERE 0", "invalid_input"},
		{"SELECT id AS email FROM orders", "export_incomplete"},
	} {
		saveReportSQL(t, "orders", tc.sql)
		_, msg := run(t, "", 1, args...)
		if calls != i+1 || !strings.Contains(msg, tc.code) || strings.Contains(msg, "private") || !strings.Contains(msg, "section 2") {
			t.Fatal(calls, msg)
		}
		if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
			t.Fatal("partial package", entries, err)
		}
	}
	saveReportSQL(t, "orders", "SELECT 'private' AS email")
	var stdout brokenReceipt
	var stderr bytes.Buffer
	if Run(t.Context(), "test", args, nil, &stdout, &stderr) != 1 || stdout.Len() == 0 {
		t.Fatal("receipt failure not propagated", stderr.String())
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reportFaults.Store(t.Name(), func() error { cancel(); return errors.New("private failure") })
	var out bytes.Buffer
	stderr.Reset()
	if Run(ctx, "test", args, nil, &out, &stderr) != 1 || out.Len() != 0 || strings.Contains(stderr.String(), "private") {
		t.Fatal("cancellation", stderr.String())
	}
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
		t.Fatal("partial package", entries, err)
	}
}
