package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/audit"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
)

const changesSQL = "SELECT id, changed, note FROM items WHERE changed >= {{lower:int}} AND changed < {{upper:int}} AND tenant = {{tenant:text}} ORDER BY changed, id"

func TestIncrementalUpdatesAndTies(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	path := schemaFile(t, "reader", `
		CREATE TABLE items(id INTEGER PRIMARY KEY, changed INTEGER, tenant TEXT, note TEXT);
		INSERT INTO items VALUES (1,9,'private_a','old'),(2,10,'private_a','first'),(3,11,'private_a','tied'),(4,11,'private_b','other');
	`)
	saveReportSQL(t, "changes", changesSQL)
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	base := []string{"--conn", "reader", "report", "incremental", "changes", "--json", "--param", "tenant=private_a"}
	window := func(code int, name, upper string, extra ...string) string {
		t.Helper()
		args := slices.Concat(base, []string{"--csv", name, "--upper", upper}, extra)
		out, msg := run(t, "", code, args...)
		if strings.Contains(out+msg, "private_") || strings.Contains(out+msg, "tied") || strings.Contains(out+msg, "SELECT") {
			t.Fatal("leaked input or results")
		}
		if code != 0 {
			return msg
		}
		var summary export.Summary
		if json.Unmarshal([]byte(out), &summary) != nil || summary.Truncated || summary.Metadata.Completeness != "complete" || !slices.Equal(summary.Files, []string{name}) {
			t.Fatal(out)
		}
		got, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(got)
	}
	const header = "\"id\",\"changed\",\"note\"\n"
	window(2, "first.csv", "11")
	if got := window(0, "first.csv", "11", "--lower", "10"); got != header+"\"2\",\"10\",\"first\"\n" {
		t.Fatal(got)
	}
	if _, err := conn.ExecContext(t.Context(), "UPDATE items SET changed=11, note='new' WHERE id=2; INSERT INTO items VALUES(5,11,'private_a','insert'),(6,14,'private_a','later')"); err != nil {
		t.Fatal(err)
	}
	window(2, "repeated.csv", "11")
	window(2, "rewind.csv", "10")
	window(2, "skip.csv", "15", "--lower", "14")
	checkErrorCode(t, window(1, "first.csv", "12"), "export_conflict", "choose_new_file")
	window(1, "bad/path.csv", "12")
	if msg := window(1, "second.csv", "12", "--limit", "2"); !strings.Contains(msg, "truncated") {
		t.Fatal(msg)
	}
	if got := window(0, "second.csv", "12", "--limit", "3"); got != header+"\"2\",\"11\",\"new\"\n\"3\",\"11\",\"tied\"\n\"5\",\"11\",\"insert\"\n" {
		t.Fatal(got)
	}
	if got := window(0, "empty.csv", "14"); got != header {
		t.Fatal(got)
	}
	window(2, "empty-again.csv", "14")
	if got := window(0, "later.csv", "15"); got != header+"\"6\",\"14\",\"later\"\n" {
		t.Fatal(got)
	}
	base[len(base)-1] = "tenant=private_b"
	if got := window(0, "other.csv", "12", "--lower", "9"); got != header+"\"4\",\"11\",\"other\"\n" {
		t.Fatal(got)
	}
	// An ordinary template run can still request any interval. It cannot
	// move a cursor or reuse one as a default.
	run(t, "", 0, "--conn", "reader", "report", "run", "changes", "--param", "tenant=private_b", "--param", "lower=8", "--param", "upper=50", "--csv", "full.csv")
	window(0, "third.csv", "13")
}

const maskedWindowSQL = "SELECT id, 'private_email' AS email, 'private_preset' AS label, {{note:text}} AS tag, 'private_phone' AS phone FROM orders WHERE id >= {{lower:int}} AND id < {{upper:int}} ORDER BY id"

func TestIncrementalDryRunMasksAndScopes(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(t.TempDir())
	dir := saveReportSQL(t, "orders", maskedWindowSQL)
	savePreset(t, dir, "weekly", "report='orders'\nformats=['csv']\nmask=['label']\ndefaults={note='private_value'}")
	auditDir := filepath.Join(t.TempDir(), "audit")
	t.Setenv(audit.Environment, auditDir)
	t.Setenv("MASK_TEST_URL", "")
	base := []string{"--conn", "acme/prod", "report", "incremental", "--preset", "weekly", "--mask", "tag", "--mask-suggested", "--json"}
	first := slices.Concat(base, []string{"--lower", "101", "--upper", "103", "--csv", "private_path.csv"})
	out, _ := run(t, "", 0, append(first, "--dry-run")...)
	help := readCommandHelp(t, "report incremental").Forms[0]
	checkHelpSchema(t, help.Result, out, true)
	if !strings.Contains(out, `"mode":"initial"`) || !strings.Contains(out, `"mask_count":3`) ||
		strings.Contains(out, "private") || strings.Contains(out, "101") || strings.Contains(out, "weekly") || strings.Contains(out, "acme") {
		t.Fatal(out)
	}
	path, _ := config.Path()
	for _, name := range []string{auditDir, "private_path.csv", filepath.Join(filepath.Dir(path), "report-checkpoints")} {
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Fatal("dry run created files", name)
		}
	}
	t.Setenv("MASK_TEST_URL", db.DemoDSN)
	out, _ = run(t, "", 0, first...)
	checkHelpSchema(t, help.Result, out, true)
	raw, err := os.ReadFile("private_path.csv")
	if err != nil || bytes.Contains(raw, []byte("private_")) || bytes.Count(raw, []byte("[REDACTED]")) != 8 || !strings.Contains(out, `"masked_columns":[1,2,3,4]`) {
		t.Fatal(string(raw), out, err)
	}
	base[1] = "reader"
	next := slices.Concat(base, []string{"--csv", "next.csv", "--upper", "104"})
	out, _ = run(t, "", 0, append(next, "--dry-run")...)
	if !strings.Contains(out, `"mode":"resume"`) {
		t.Fatal("alias and profile did not share a checkpoint")
	}
	run(t, "", 1, "--conn", "reader", "report", "incremental", "orders", "--param", "note=private_value", "--upper", "104", "--csv", "next.csv")
	out, _ = run(t, "", 0, next...)
	if !strings.Contains(out, `"row_count":1`) {
		t.Fatal(out)
	}
	base[1] = "second"
	run(t, "", 0, append(base, "--lower", "101", "--upper", "103", "--csv", "second.csv")...)
	raw, err = os.ReadFile(filepath.Join(auditDir, "audit.jsonl"))
	if err != nil || !bytes.Contains(raw, []byte(`"action":"report incremental"`)) || bytes.Contains(raw, []byte("private")) || bytes.Contains(raw, []byte("orders")) {
		t.Fatal("unsafe or missing incremental audit", err)
	}
}

func TestIncrementalDriftAndReset(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(t.TempDir())
	saveReportSQL(t, "orders", maskedWindowSQL)
	base := []string{"--conn", "reader", "report", "incremental", "orders", "--json", "--param", "note=private_value"}
	run(t, "", 0, append(base, "--lower", "100", "--upper", "103", "--csv", "initial.csv")...)
	next := slices.Concat(base, []string{"--upper", "105", "--csv", "next.csv"})
	t.Setenv("MASK_TEST_URL", "postgres://private_user:private_password@private_host:badport/private_db")
	_, msg := run(t, "", 1, next...)
	if !strings.Contains(msg, "changed") || strings.Contains(msg, "private_") {
		t.Fatal(msg)
	}
	t.Setenv("MASK_TEST_URL", db.DemoDSN)
	saveReportSQL(t, "orders", maskedWindowSQL+" ")
	run(t, "", 1, next...)
	reset := []string{"--lower", "101", "--reset", "--yes"}
	run(t, "", 0, slices.Concat(next, reset, []string{"--dry-run"})...)
	run(t, "", 1, slices.Concat(next, reset, []string{"--limit", "1"})...)
	saveReportSQL(t, "orders", maskedWindowSQL)
	if out, _ := run(t, "", 0, next...); !strings.Contains(out, `"row_count":2`) {
		t.Fatal("failed reset moved previous cursor", out)
	}
	saveReportSQL(t, "orders", maskedWindowSQL+" ")
	out, _ := run(t, "", 0, slices.Concat(base, reset, []string{"--upper", "103", "--csv", "reset.csv"})...)
	if !strings.Contains(out, `"row_count":2`) {
		t.Fatal(out)
	}
	run(t, "", 0, append(base, "--upper", "104", "--csv", "after.csv")...)
}

func TestIncrementalFailureAndCancellation(t *testing.T) {
	for _, mode := range []string{"driver", "cancel", "conflict"} {
		t.Run(mode, func(t *testing.T) {
			reportMaskProfiles(t)
			t.Chdir(t.TempDir())
			saveReportSQL(t, "orders", fmt.Sprintf("SELECT id, lazydb_report_fault('%s') AS email FROM orders WHERE id >= {{lower:int}} AND id < {{upper:int}} ORDER BY id", t.Name()))
			args := []string{"--conn", "reader", "report", "incremental", "orders", "--lower", "100", "--upper", "104", "--csv", "test.csv", "--json"}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			fired := false
			reportFaults.Store(t.Name(), func() error {
				if fired {
					return nil
				}
				fired = true
				switch mode {
				case "driver":
					return errors.New("private_driver_error")
				case "cancel":
					cancel()
				case "conflict":
					return os.WriteFile("test.csv", []byte("other"), 0600)
				}
				return nil
			})
			defer reportFaults.Delete(t.Name())
			var stdout, stderr bytes.Buffer
			if code := Run(ctx, "test", args, nil, &stdout, &stderr); code != 1 || stdout.Len() != 0 || !fired || strings.Contains(stderr.String(), "private_") {
				t.Fatal(code, stdout.String(), stderr.String())
			}
			if mode == "cancel" {
				checkErrorCode(t, stderr.String(), "cancelled", "stop")
			}
			if mode == "conflict" {
				if data, err := os.ReadFile("test.csv"); err != nil || string(data) != "other" {
					t.Fatal("concurrent output clobbered")
				}
				if err := os.Remove("test.csv"); err != nil {
					t.Fatal(err)
				}
			}
			if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
				t.Fatal("partial output", entries, err)
			}
			run(t, "", 0, args...)
		})
	}
}

func TestIncrementalRequiredMaskOnEmptyWindow(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(t.TempDir())
	args := []string{"--conn", "reader", "report", "incremental", "orders", "--lower", "1", "--upper", "2", "--csv", "empty.csv", "--json"}
	saveReportSQL(t, "orders", "SELECT id FROM orders WHERE id >= {{lower:int}} AND id < {{upper:int}}")
	_, msg := run(t, "", 1, args...)
	if strings.Contains(strings.ToLower(msg), "email") {
		t.Fatal("mask name exposed")
	}
	saveReportSQL(t, "orders", "SELECT id AS email FROM orders WHERE id >= {{lower:int}} AND id < {{upper:int}}")
	out, _ := run(t, "", 0, args...)
	if !strings.Contains(out, `"row_count":0`) || !strings.Contains(out, `"masked_columns":[0]`) {
		t.Fatal(out)
	}
}

func TestIncrementalLostReceipt(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(t.TempDir())
	saveReportSQL(t, "orders", maskedWindowSQL)
	base := []string{"--conn", "reader", "report", "incremental", "orders", "--param", "note=private_value", "--json"}
	args := slices.Concat(base, []string{"--lower", "101", "--upper", "104", "--csv", "first.csv"})
	var stdout brokenReceipt
	var stderr bytes.Buffer
	if code := Run(t.Context(), "test", args, nil, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "checkpoint advanced") {
		t.Fatal("unexpected receipt failure", code, stderr.String())
	}
	run(t, "", 2, append(args, "--dry-run")...)
	out, _ := run(t, "", 0, append(base, "--upper", "105", "--csv", "next.csv")...)
	if !strings.Contains(out, `"row_count":1`) {
		t.Fatal(out)
	}
}
