package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/receipts"
)

const skillCustomerSQL = "SELECT name FROM customers ORDER BY customer_id"

func (d skillDemo) checkMaskedCustomers(t *testing.T, file string) []byte {
	t.Helper()
	csv, err := os.ReadFile(filepath.Join(d.home, file))
	if err != nil || string(csv) != "\"name\"\n"+strings.Repeat("\"[REDACTED]\"\n", 5) {
		t.Fatal("expected only the header and five redactions")
	}
	return csv
}

func (d skillDemo) verifyCustomers(t *testing.T, manifest string) string {
	t.Helper()
	var verified export.Verification
	check := d.run(t, nil, "report", "verify", manifest, "--require-mask", "0")
	if json.Unmarshal(check, &verified) != nil || !verified.OK || !verified.Observed.OK ||
		verified.Declared.RowCount != 5 || len(verified.Declared.Files) != 1 ||
		verified.Declared.Files[0].Name != "data.csv" || len(verified.Declared.Files[0].SHA256) != 64 {
		t.Fatal("expected a verified single-file delivery")
	}
	return verified.Declared.Files[0].SHA256
}

// Exercise the delivery in docs/agent-skill.md with a private working directory.
func (d skillDemo) delivery(t *testing.T) {
	sql := []byte(skillCustomerSQL)
	preview := d.run(t, sql, "--demo", "query", "--limit", "2")
	checkSkillJSON(t, d.run(t, preview, "render", "--mask", "name"),
		`{"columns":["name"],"rows":[["[REDACTED]"],["[REDACTED]"]],"row_count":2,"truncated":true}`)

	// An offline conversion cannot turn the preview into a complete export.
	cmd := d.command(t.Context(), "render", "--mask", "name", "--require-complete", "--csv", "sample.csv", "--json")
	cmd.Stdin = bytes.NewReader(preview)
	out, err := cmd.Output()
	exit, ok := err.(*exec.ExitError)
	var failure struct{ Error struct{ Code string } }
	if !ok || exit.ExitCode() != 1 || len(out) != 0 || json.Unmarshal(exit.Stderr, &failure) != nil ||
		failure.Error.Code != "export_incomplete" {
		t.Fatal("expected a strict export to reject the partial preview without a receipt")
	}
	if _, err := os.Stat(filepath.Join(d.home, "sample.csv")); !os.IsNotExist(err) {
		t.Fatal("partial file left behind")
	}

	if err := os.Mkdir(filepath.Join(d.home, "out"), 0700); err != nil {
		t.Fatal(err)
	}
	const file, manifest = "out/data.csv", "out/manifest.json"
	receipt := d.run(t, sql, "--demo", "report", "--mask", "name", "--require-complete",
		"--csv", file, "--manifest", manifest)
	checkSkillJSON(t, receipt, `{"files":["out/data.csv"],"manifest":"out/manifest.json","row_count":5,"truncated":false,
		"metadata":{"scope":"query_result","completeness":"complete","limit":0,"output_truncated":false,"masked_columns":[0]}}`)
	if err := os.WriteFile(filepath.Join(d.home, "receipt.json"), receipt, 0600); err != nil {
		t.Fatal(err)
	}

	digest := d.verifyCustomers(t, manifest)
	csv := d.checkMaskedCustomers(t, file)
	var inventory export.BundleInventory
	result := d.run(t, nil, "report", "bundle", "--receipt", "receipt.json", "--include", file, "--zip", "delivery.zip")
	if json.Unmarshal(result, &inventory) != nil || len(inventory.Files) != 1 || inventory.Files[0].Name != "report.csv" ||
		inventory.Files[0].SHA256 != digest || inventory.RowCount != 5 || inventory.Truncated {
		t.Fatal("bundle inventory differs from the verified delivery")
	}
	archive, err := zip.OpenReader(filepath.Join(d.home, "delivery.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	packed, err := fs.ReadFile(archive, "report.csv")
	if err != nil || !bytes.Equal(packed, csv) {
		t.Fatal("ZIP does not contain the reviewed CSV")
	}
}

func (d skillDemo) reconcileDelivery(t *testing.T) {
	if err := os.Mkdir(filepath.Join(d.home, "recovery"), 0700); err != nil {
		t.Fatal(err)
	}
	const file, manifest = "recovery/data.csv", "recovery/manifest.json"
	// The fixture operator knows the export finished. Discard its stdout so the
	// client has only private history and the original files to work with.
	cmd := d.command(t.Context(), "--demo", "report", "--mask", "name", "--require-complete",
		"--csv", file, "--manifest", manifest, "--keep-receipts", "1", "--json")
	cmd.Stdin = strings.NewReader(skillCustomerSQL)
	if err := cmd.Run(); err != nil {
		t.Fatal("could not prepare the lost response")
	}
	var page receipts.Page
	history := d.run(t, nil, "receipts", "list", "demo")
	if json.Unmarshal(history, &page) != nil || page.Truncated || len(page.Receipts) != 1 ||
		bytes.Contains(history, []byte("data.csv")) {
		t.Fatal("expected one saved demo receipt without the private filename")
	}
	r := page.Receipts[0]
	if r.RowCount != 5 || r.Metadata.Completeness != "complete" || len(r.Files) != 1 || r.Files[0].Status != "available" {
		t.Fatal("could not locate the finished export")
	}
	d.verifyCustomers(t, manifest)
	d.checkMaskedCustomers(t, file)
}
