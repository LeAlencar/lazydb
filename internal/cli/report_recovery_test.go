package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/testutil"
)

func recoveryFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Inject cancellation synchronously at a cooperative check. Run wraps its
// caller's context for signals and timeouts, so pass this context directly
// to the command handler for the interrupted attempt.
type reportRecoveryContext struct {
	context.Context
	cancel context.CancelFunc
	ready  func() bool
}

func (c reportRecoveryContext) Err() error {
	if c.ready() {
		c.cancel()
	}
	return c.Context.Err()
}

func cancelReportAt(t *testing.T, args []string, ready func() bool) {
	t.Helper()
	var o options
	f := o.flags()
	if err := f.Parse(args); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fault := reportRecoveryContext{ctx, cancel, ready}
	var stdout, stderr bytes.Buffer
	p := printer{out: &stdout, err: &stderr, machine: true}
	var code int
	switch f.Arg(1) {
	case "verify":
		code = o.verifyReport(fault, f, "", p)
	case "incremental":
		o.limit = 0 // unlimited by default for report
		code = p.incrementalReport(fault, o, f.Arg(2), nil)
	default:
		t.Fatal("unexpected recovery command")
	}
	if code != 1 || ctx.Err() != context.Canceled || stdout.Len() != 0 {
		t.Fatal("expected cancellation without a result", code, stdout.String(), stderr.String())
	}
	checkErrorCode(t, stderr.String(), "cancelled", "stop")
}

func TestReportVerificationRecovery(t *testing.T) {
	isolatedCLI(t)
	dir := testutil.RealTempDir(t)
	t.Chdir(dir)
	run(t, "", 0, "--demo", "report", "SELECT hex(zeroblob(262144)) AS data",
		"--csv", "data.csv", "--manifest", "delivery.json", "--json")
	manifest := recoveryFile(t, "delivery.json")
	args := []string{"report", "verify", "delivery.json", "data.csv", "--json"}
	// One explicit selection avoids a directory walk. Two initial checks
	// and three 64 KiB reads put the sixth check inside the digest loop.
	checks := 0
	cancelReportAt(t, args, func() bool {
		checks++
		return checks == 6
	})
	checkReportFilesClosed(t, dir)
	result, _ := run(t, "", 0, args...)
	var v export.Verification
	if json.Unmarshal([]byte(result), &v) != nil || !v.OK || recoveryFile(t, "delivery.json") != manifest {
		t.Fatal("interrupted verification changed the delivery", result)
	}
}

func TestIncrementalCheckpointCancellation(t *testing.T) {
	testIncrementalRecovery(t, func(args []string, store string) {
		// The new checkpoint has been synced and closed. Cancel before the
		// rename so the existing cursor must still be authoritative.
		cancelReportAt(t, args, func() bool {
			staged, err := fs.Glob(os.DirFS(store), ".checkpoint-*")
			if err != nil || len(staged) != 1 {
				return false
			}
			info, err := os.Stat(filepath.Join(store, staged[0]))
			return err == nil && info.Size() > 0
		})
	})
}

func testIncrementalRecovery(t *testing.T, interrupt func([]string, string)) {
	t.Helper()
	reportMaskProfiles(t)
	t.Chdir(t.TempDir())
	reports := saveReportSQL(t, "orders", "SELECT id, 'private_value' AS email FROM orders WHERE id >= {{lower:int}} AND id < {{upper:int}} ORDER BY id")
	store := filepath.Join(filepath.Dir(reports), "report-checkpoints")
	window := func(upper, name string) []string {
		return []string{"--conn", "reader", "report", "incremental", "orders", "--upper", upper, "--csv", name, "--json"}
	}
	run(t, "", 0, append(window("104", "first.csv"), "--lower", "101")...)
	first := recoveryFile(t, "first.csv")
	paths, err := fs.Glob(os.DirFS(store), "*.json")
	if err != nil || len(paths) != 1 {
		t.Fatal("expected one initial checkpoint", paths, err)
	}
	checkpoint := filepath.Join(store, paths[0])
	before := recoveryFile(t, checkpoint)
	args := window("106", "unconfirmed.csv")
	interrupt(args, store)
	const header = "\"id\",\"email\"\n"
	const replay = header + "\"104\",\"[REDACTED]\"\n\"105\",\"[REDACTED]\"\n"
	if recoveryFile(t, "unconfirmed.csv") != replay || recoveryFile(t, checkpoint) != before {
		t.Fatal("expected a complete masked CSV and the previous checkpoint")
	}
	for _, dir := range []string{".", store} {
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
			t.Fatal("expected only the two CSVs and the checkpoint and lock", entries, err)
		}
	}
	_, msg := run(t, "", 1, args...)
	checkErrorCode(t, msg, "export_conflict", "choose_new_file")
	run(t, "", 2, append(window("108", "skip.csv"), "--lower", "106")...)
	retry := window("106", "retry.csv")
	plan, _ := run(t, "", 0, append(retry, "--dry-run")...)
	if !strings.Contains(plan, `"mode":"resume"`) || recoveryFile(t, checkpoint) != before {
		t.Fatal("failed retry or dry run moved the checkpoint", plan)
	}
	result, _ := run(t, "", 0, retry...)
	var receipt export.Summary
	if json.Unmarshal([]byte(result), &receipt) != nil || receipt.RowCount != 2 || receipt.Truncated ||
		!slices.Equal(receipt.Files, []string{"retry.csv"}) || recoveryFile(t, "retry.csv") != replay {
		t.Fatal("retry skipped the unconfirmed window", result)
	}
	run(t, "", 2, append(retry, "--dry-run")...)
	run(t, "", 0, window("108", "next.csv")...)
	if recoveryFile(t, "next.csv") != header+"\"106\",\"[REDACTED]\"\n\"107\",\"[REDACTED]\"\n" ||
		recoveryFile(t, "first.csv") != first || recoveryFile(t, "unconfirmed.csv") != replay {
		t.Fatal("recovery lost rows or altered an earlier file")
	}
}
