package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/cli"
)

// Use the documented CLI export as the source for a real keyboard journey.
func TestReportCenterTerminal(t *testing.T) {
	p := startTerminal(t, "--demo")
	p.expect("› 101", "7 rows", "211.25")
	t.Setenv("HOME", p.cmd.Dir)
	t.Setenv("XDG_CONFIG_HOME", p.cmd.Dir)
	t.Setenv("LAZYDB_DSN", "")
	t.Setenv("LAZYDB_AUDIT_DIR", "")
	dir := filepath.Join(p.cmd.Dir, "lazydb", "reports")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const statement = "SELECT id, customer_id, total FROM orders ORDER BY id"
	if err := os.WriteFile(filepath.Join(dir, "orders.sql"), []byte(statement), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--demo", "report", "run", "orders", "--limit", "2", "--mask", "customer_id",
		"--csv", filepath.Join(p.cmd.Dir, "sample.csv"), "--keep-receipts", "10", "--json"}
	var stderr bytes.Buffer
	if code := cli.Run(t.Context(), version, args, strings.NewReader(""), io.Discard, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatal(code, stderr.String())
	}

	p.send(":\x12SELECT 42") // Edit a draft so we can check focus on return.
	p.expect("SELECT 42", "F5 run all")
	p.send("\x0breport center")
	p.expect("› Report Center", "Browse local outcomes")
	p.send("\rorders")
	p.expect("[Templates]", "› orders", "2 rows · incomplete", "Masks [1]")
	p.resize(32, 12)
	p.expect("[Templates]", "tab next", "2 rows · incomplete")
	p.send("\t")
	p.expect("[Receipts]", "› #1 orders", "^P paths")
	if strings.Contains(p.screen.String(), "sample.csv") {
		t.Fatal("revealed path during navigation")
	}
	p.resize(80, 24)
	p.expect("[Receipts]", "Receipt #1 CSV", "UTC")
	p.send("\x10") // Ctrl+P
	p.expect("Receipt #1 paths", "CSV · available", "sample.csv")
	p.send("\x1b")
	p.expect("[Receipts]", "› #1 orders")
	p.send("\r")
	p.expect("Saved report", "Masks", "Ctrl+P review sample")
	p.send("\x1b")
	p.expect("[Receipts]", "› #1 orders", "/ orders")
	p.send("\x1b")
	p.expect("SELECT 42", "F5 run all")
	p.quit()
}
