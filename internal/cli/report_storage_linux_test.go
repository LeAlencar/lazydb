package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/export"
	"golang.org/x/sys/unix"
)

// Only a disposable child has a file size limit. The masked CSVs fit, but
// the manifest, ZIP and replacement checkpoint each get a short write.
// Ignoring SIGXFSZ lets the real CLI handle the write error and clean up.
func TestReportStorageRecovery(t *testing.T) {
	if args := flag.Args(); len(args) > 0 && args[0] == "lazydb-test-short-write" {
		signal.Ignore(unix.SIGXFSZ)
		if err := unix.Setrlimit(unix.RLIMIT_FSIZE, &unix.Rlimit{Cur: 128, Max: 128}); err != nil {
			t.Fatal(err)
		}
		os.Exit(Run(t.Context(), "test", args[1:], nil, os.Stdout, os.Stderr))
	}
	t.Run("delivery", testDeliveryShortWrite)
	t.Run("checkpoint", func(t *testing.T) {
		testIncrementalRecovery(t, func(args []string, _ string) {
			reportShortWrite(t, args, "CSV published but checkpoint not advanced")
		})
	})
}

func reportShortWrite(t *testing.T, args []string, stage string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	child := []string{"-test.run=^TestReportStorageRecovery$", "--", "lazydb-test-short-write"}
	cmd := exec.CommandContext(ctx, exe, append(child, args...)...)
	home := os.Getenv("XDG_CONFIG_HOME")
	cmd.Env = []string{"XDG_CONFIG_HOME=" + home, "HOME=" + home,
		"MASK_TEST_URL=demo:", "GORACE=atexit_sleep_ms=0"}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || stdout.Len() != 0 ||
		!strings.Contains(stderr.String(), stage) || strings.Contains(stderr.String(), "private_value") {
		t.Fatalf("expected %q without a receipt, got %v, stdout %q, stderr %q", stage, err, stdout.String(), stderr.String())
	}
	checkErrorCode(t, stderr.String(), "operation_failed", "stop")
}

func testDeliveryShortWrite(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	if err := os.WriteFile("previous.csv", []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	report := []string{"--demo", "report", "SELECT id, 'private_value' AS email FROM orders WHERE id < 103 ORDER BY id",
		"--mask", "email", "--csv", "orders.csv", "--manifest", "delivery.json", "--keep-receipts", "1", "--json"}
	reportShortWrite(t, report, "delivery.json")
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 1 || recoveryFile(t, "previous.csv") != "keep" {
		t.Fatal("manifest failure left partial outputs or changed earlier files", entries, err)
	}
	if _, err := os.Stat(receiptDir(t)); !os.IsNotExist(err) {
		t.Fatal("failed report touched receipt history", err)
	}

	receipt, _ := run(t, "", 0, report...)
	verify := []string{"report", "verify", "delivery.json", "orders.csv", "--require-mask", "1", "--json"}
	verified, _ := run(t, "", 0, verify...)
	var v export.Verification
	if json.Unmarshal([]byte(verified), &v) != nil || !v.OK || v.Declared.RowCount != 2 || len(v.Declared.Files) != 1 {
		t.Fatal("retry did not verify", verified)
	}
	if err := os.WriteFile("receipt.json", []byte(receipt), 0600); err != nil {
		t.Fatal(err)
	}
	bundle := []string{"report", "bundle", "--receipt", "receipt.json", "--include", "orders.csv", "--zip", "delivery.zip", "--json"}
	reportShortWrite(t, bundle, "could not finish the ZIP")
	if _, err := os.Stat("delivery.zip"); !os.IsNotExist(err) {
		t.Fatal("partial ZIP survived", err)
	}
	if after, _ := run(t, "", 0, verify...); after != verified || recoveryFile(t, "receipt.json") != receipt {
		t.Fatal("ZIP failure changed the original delivery")
	}

	result, _ := run(t, "", 0, bundle...)
	var inventory export.BundleInventory
	if json.Unmarshal([]byte(result), &inventory) != nil || len(inventory.Files) != 1 ||
		inventory.Files[0].SHA256 != v.Declared.Files[0].SHA256 {
		t.Fatal("retry inventory disagrees with the verified export", result)
	}
	archive, err := zip.OpenReader("delivery.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	for name, want := range map[string]string{"report.csv": recoveryFile(t, "orders.csv"), "inventory.json": result} {
		if got, err := fs.ReadFile(archive, name); err != nil || string(got) != want {
			t.Fatal("wrong recovered ZIP entry", name, err)
		}
	}
}
