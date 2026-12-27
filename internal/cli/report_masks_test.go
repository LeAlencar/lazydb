package cli

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/ledongthuc/pdf"
)

// All profiles share one URL. Selection must use the requested profile and
// template, even after saving a different profile as active.
func reportMaskProfiles(t *testing.T) {
	t.Helper()
	isolatedCLI(t)
	t.Setenv("MASK_TEST_URL", db.DemoDSN)
	var cfg config.Config
	if err := json.Unmarshal([]byte(`{"connections":[
		{"name":"reader","env":"MASK_TEST_URL","required_report_masks":{"orders":[" Email "],"count":["total"]}},
		{"name":"second","env":"MASK_TEST_URL","required_report_masks":{"orders":["tag"]}},
		{"name":"plain","env":"MASK_TEST_URL"}],"active_conn_index":2,
		"clients":[{"name":"acme","profiles":["reader"],"aliases":{"prod":"reader"}},
		           {"name":"beta","profiles":["second"],"aliases":{"prod":"second"}}]}`), &cfg); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(&cfg); err != nil {
		t.Fatal(err)
	}
}

func TestRequiredReportMaskScope(t *testing.T) {
	reportMaskProfiles(t)
	const sql = `SELECT 'private-one' AS email, 'private-two' AS email, NULL AS EMAIL, '' AS " email ", 'three' AS tag`
	dir := saveReportSQL(t, "orders", sql)
	saveReportSQL(t, "other", sql)
	const plain = `["private-one","private-two",null,"","three"]`
	for _, tc := range []struct {
		profile, name, want string
	}{
		{"reader", "orders", `["[REDACTED]","[REDACTED]",null,"[REDACTED]","three"]`},
		{"acme/prod", "orders", `["[REDACTED]","[REDACTED]",null,"[REDACTED]","three"]`},
		{"second", "orders", `["private-one","private-two",null,"","[REDACTED]"]`},
		{"beta/prod", "orders", `["private-one","private-two",null,"","[REDACTED]"]`},
		{"plain", "orders", plain},
		{"reader", "other", plain},
	} {
		out, _ := run(t, "", 0, "--conn", tc.profile, "report", "preview", tc.name, "--json")
		if !strings.Contains(out, tc.want) {
			t.Errorf("wrong mask for %s/%s: %s", tc.profile, tc.name, out)
		}
	}
	out, _ := run(t, "", 0, "--demo", "report", "preview", "orders", "--json")
	if !strings.Contains(out, plain) {
		t.Fatal("profile rules applied to an unnamed demo target")
	}
	out, _ = run(t, "", 0, "--conn", "reader", "report", "preview", "orders", "--mask", "tag", "--json")
	if !strings.Contains(out, `["[REDACTED]","[REDACTED]",null,"[REDACTED]","[REDACTED]"]`) {
		t.Fatal(out)
	}
	csv, html := filepath.Join(t.TempDir(), "out.csv"), filepath.Join(t.TempDir(), "out.html")
	out, _ = run(t, "", 0, "--conn", "acme/prod", "report", "run", "orders", "--csv", csv, "--html", html, "--json")
	if strings.Contains(out, "private-") || !strings.Contains(out, `"row_count":1`) {
		t.Fatal("unexpected report receipt", out)
	}
	for _, file := range []string{csv, html} {
		data, err := os.ReadFile(file)
		if err != nil || bytes.Contains(data, []byte("private-")) || bytes.Count(data, []byte("[REDACTED]")) != 3 || !bytes.Contains(data, []byte("three")) {
			t.Fatal("incorrect duplicate or NULL handling", file, err)
		}
	}
	// Direct SQL is independent, even if the file is the same template.
	dest := filepath.Join(t.TempDir(), "direct.csv")
	run(t, "", 0, "--conn", "reader", "report", "-f", filepath.Join(dir, "orders.sql"), "--csv", dest)
	if raw, err := os.ReadFile(dest); err != nil || !bytes.Contains(raw, []byte(`"private-one","private-two",\N,"","three"`)) {
		t.Fatal("profile rules changed direct SQL", err)
	}
}

func TestRequiredReportMaskSecondaryOutputs(t *testing.T) {
	reportMaskProfiles(t)
	saveReportSQL(t, "orders", `SELECT 'private-profile' AS email, 'private-call' AS tag, 7 AS amount`)
	args := []string{"--conn", "reader", "report", "run", "orders", "--mask", "tag", "--chart", "bar", "--x", "email", "--y", "amount"}
	out, _ := run(t, "", 0, args...)
	if strings.Contains(out, "private-") || !strings.Contains(out, "[REDACTED]") {
		t.Fatal("terminal chart did not use the masked result")
	}
	out, _ = run(t, "", 0, append(args, "--json", "--output-dir", t.TempDir(),
		"--output-format", "csv", "--output-format", "html", "--output-format", "xlsx", "--output-format", "parquet", "--output-format", "pdf")...)
	var result export.Summary
	if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Files) != 5 || strings.Contains(out, "private-") {
		t.Fatal("unexpected report receipt", err)
	}
	for _, file := range result.Files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		switch filepath.Ext(file) {
		case ".pdf":
			doc, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			page, err := doc.Page(1).GetPlainText(nil)
			if err != nil {
				t.Fatal(err)
			}
			data = []byte(page)
		case ".xlsx":
			z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			data, err = fs.ReadFile(z, "xl/worksheets/sheet1.xml")
			if err != nil {
				t.Fatal(err)
			}
		}
		if bytes.Contains(data, []byte("private-")) || bytes.Count(data, []byte("[REDACTED]")) < 2 {
			t.Fatal("missing combined masks in", file)
		}
	}

	saveReportSQL(t, "count", `SELECT 'private-metric' AS total`)
	layout := writeLayout(t, `{"title":"Review","sections":[
		{"name":"Orders","report":"orders","mask":["tag"],"limit":1,"chart":{"kind":"bar","x":"email","y":"amount"}},
		{"name":"Count","report":"count","metric":true,"limit":1}
	]}`)
	page := filepath.Join(t.TempDir(), "dashboard.html")
	out, _ = run(t, "", 0, "--conn", "reader", "dashboard", "-f", layout, "--html", page, "--json")
	data, err := os.ReadFile(page)
	if err != nil || strings.Contains(out, "private-") || bytes.Contains(data, []byte("private-")) || bytes.Count(data, []byte("[REDACTED]")) < 3 {
		t.Fatal("unmasked dashboard", err)
	}
}

func TestRequiredReportMaskEmptyAndFailure(t *testing.T) {
	reportMaskProfiles(t)
	saveReportSQL(t, "orders", `SELECT 'private-value' AS email WHERE 0`)
	out, _ := run(t, "", 0, "--conn", "reader", "report", "preview", "orders", "--json")
	if !strings.Contains(out, `"rows":[]`) {
		t.Fatal(out)
	}
	dir := t.TempDir()
	layout := writeLayout(t, `{"title":"Page","sections":[{"name":"Orders","report":"orders","limit":1}]}`)
	for _, sql := range []string{`SELECT 'private-value' AS tag WHERE 0`, `SELECT 'private-value' AS tag`, `SELECT private_column AS email`} {
		saveReportSQL(t, "orders", sql)
		for _, args := range [][]string{
			{"report", "preview", "orders"},
			{"report", "run", "orders", "--csv", filepath.Join(dir, "out.csv"), "--html", filepath.Join(dir, "out.html")},
			{"dashboard", "-f", layout, "--html", filepath.Join(dir, "page.html")},
		} {
			_, stderr := run(t, "", 1, append([]string{"--conn", "reader", "--json"}, args...)...)
			if !json.Valid([]byte(stderr)) || strings.Contains(stderr, "private") || strings.Contains(stderr, "SELECT") || strings.Contains(stderr, "Email") {
				t.Fatal("unsafe error", stderr)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatal("partial files", files, err)
			}
		}
	}
}
