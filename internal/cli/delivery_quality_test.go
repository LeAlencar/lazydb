package cli

import (
	"database/sql"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/testutil"
)

func TestDeliveryQualityBoundaries(t *testing.T) {
	for _, tc := range []struct {
		delta, prior, threshold int
		fail                    bool
	}{
		{0, 10, 0, false}, {1, 10, 0, true}, {1, 3, 33, true}, {1, 3, 34, false},
		{3, 12, 25, false}, {4, 12, 25, true}, {12, 12, 100, false},
		{math.MaxInt, math.MaxInt, 100, false}, {math.MaxInt, math.MaxInt - 1, 100, true},
		{math.MaxInt, math.MaxInt, math.MaxInt, false},
	} {
		v := qualityLimit{&tc.threshold}
		if v.exceeded(tc.delta, tc.prior) != tc.fail {
			t.Fatal(tc)
		}
	}
}

func TestDeliveryQualityDrop(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(testutil.RealTempDir(t))
	path := schemaFile(t, "fixture", "CREATE TABLE sample(id INTEGER PRIMARY KEY)")
	t.Setenv("MASK_TEST_URL", config.SQLiteDSN(path))
	setRows := func(n int) {
		t.Helper()
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err = db.ExecContext(t.Context(), `DELETE FROM sample;
			WITH RECURSIVE seq(id) AS (VALUES(1) UNION ALL SELECT id+1 FROM seq WHERE id < ?)
			INSERT INTO sample SELECT id FROM seq WHERE id <= ?`, n, n); err != nil {
			t.Fatal(err)
		}
	}
	saveReportSQL(t, "orders", fmt.Sprintf("SELECT id, lazydb_report_fault('%s') AS email, {{private_arg:text}} AS tag FROM sample", t.Name()))
	calls := 0
	reportFaults.Store(t.Name(), func() error { calls++; return nil })
	defer reportFaults.Delete(t.Name())
	const param = "--param=private_arg=private_value"
	retained := 0
	seed := func(profile, id, arg string) {
		t.Helper()
		retained++
		run(t, "", 0, "report", "run", "orders", "--conn", profile, "--delivery-id", id, arg, "--mask=email,tag",
			"--keep-receipts=20", "--csv", filepath.Join(t.TempDir(), "seed.csv"))
	}
	base := []string{"--conn=acme/prod", "report", "deliver", "orders", param, "--mask=email,tag", "--require-mask=1",
		"--output-format=csv", "--output-format=html", "--zip=private.zip", "--delivery-id=private_current", "--json"}
	check := func(rule string, flags ...string) {
		t.Helper()
		args := slices.Concat(base, flags)
		if rule == "" {
			out, _ := run(t, "", 0, args...)
			r, files := readDeliveredZIP(t, out)
			if !slices.Equal(r.Metadata.MaskedColumns, []int{1, 2}) || strings.Contains(files["report.csv"], "private_value") || os.Remove("private.zip") != nil {
				t.Fatal(out)
			}
		} else {
			_, msg := run(t, "", 1, args...)
			checkHelpSchema(t, readCommandHelp(t, "report deliver").ErrorSchema, msg, true)
			if !strings.Contains(msg, `"quality_rule":"`+rule+`"`) || strings.Contains(msg, "private") || strings.Contains(msg, "SELECT") || strings.Contains(msg, "acme") {
				t.Fatal(msg)
			}
		}
		if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
			t.Fatal("staged files or ZIP left behind", entries, err)
		}
		out, _ := run(t, "", 0, "receipts", "list", "--json")
		if strings.Count(out, `"row_count":`) != retained {
			t.Fatal("history unexpectedly changed", out)
		}
	}
	setRows(8)
	check("missing_baseline", "--max-drop-percent=25")
	if _, err := os.Stat(filepath.Join(filepath.Dir(receiptDir(t)), receiptKey)); !os.IsNotExist(err) {
		t.Fatal("check created a key")
	}
	seed("beta/prod", "private_other", param)
	seed("reader", "private_current", param)
	seed("reader", "private_filter", param)
	seed("reader", "private_filter", "--param=private_arg=other")
	check("missing_baseline", "--max-drop-percent=25")
	seed("reader", "private_prior", param)
	setRows(6)
	seed("reader", "private_current", param)
	calls = 0
	check("max_drop_percent", "--max-drop-percent=24")
	if calls != 6 {
		t.Fatal("expected only the current read", calls)
	}
	check("", "--max-drop-percent=25", "--max-rise-percent=0", "--min-rows=6", "--max-rows=6")
	check("min_rows", "--max-drop-percent=25", "--min-rows=7")
	check("max_rows", "--max-drop-percent=25", "--max-rows=5")
	check("missing_baseline", "--max-drop-percent=25", "--limit=10")
	setRows(10)
	check("max_rise_percent", "--max-rise-percent=24")
	check("", "--max-rise-percent=25")
	setRows(0)
	check("max_drop_percent", "--max-drop-percent=99")
	check("", "--max-drop-percent=100", "--max-rows=0")
	seed("reader", "private_empty", param)
	check("empty_baseline", "--max-drop-percent=100")
	setRows(1)
	check("empty_baseline", "--max-rise-percent=100")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Clients[0].Name = "replacement"
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	base[0] = "--conn=replacement/prod"
	check("missing_baseline", "--max-drop-percent=25")
}

func TestDeliveryQualityCurrentPeriod(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(testutil.RealTempDir(t))
	saveReportSQL(t, "orders", "SELECT 1 AS id, 2 AS n, {{m:month}} AS email")
	common := []string{"--conn=reader", "--param=m=2026-02", "--limit=5"}
	run(t, "", 0, append(common, "report", "run", "orders", "--delivery-id=seed", "--keep-receipts=3", "--csv=seed.csv")...)
	contract := saveContract(t, `{"version":2,"columns":[{"label":"id","types":["integer"],"nullable":false},{"label":"n","types":["integer"],"nullable":false},{"label":"email","types":["text"],"nullable":false,"allowed":["[REDACTED]"]}]}`)
	args := slices.Concat(common, []string{"report", "deliver", "orders", "--delivery-id=current", "--max-drop-percent=0", "--period=m", "--key=id", "--value=n", "--contract", contract, "--output-format=csv", "--zip=current.zip"})
	_, msg := run(t, "", 1, append(args, "--require-mask=1")...)
	if !strings.Contains(msg, "export_unverified") {
		t.Fatal(msg)
	}
	out, _ := run(t, "", 0, append(args, "--require-mask=2")...)
	readDeliveredZIP(t, out)
}
