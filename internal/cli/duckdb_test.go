package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestDuckDBDiscovery(t *testing.T) {
	isolatedCLI(t)
	for _, cmd := range []string{"drivers", "--help"} {
		out, _ := run(t, "", 0, cmd, "--json")
		if cmd == "drivers" {
			checkHelpSchema(t, readCommandHelp(t, "drivers").Forms[0].Result, out, true)
		}
		var doc struct {
			Drivers []struct {
				ID, Example, Setup string
				Available          *bool
			}
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal(err)
		}
		seen := 0
		for _, d := range doc.Drivers {
			if d.ID != "duckdb" {
				continue
			}
			seen++
			if d.Available == nil || *d.Available != db.DuckDBAvailable || !strings.HasPrefix(d.Example, "duckdb:") || !db.DuckDBAvailable && !strings.Contains(d.Setup, "-tags duckdb") {
				t.Fatalf("bad DuckDB discovery in %s: %+v", cmd, d)
			}
		}
		if seen != 1 {
			t.Fatalf("expected one DuckDB entry in %s", cmd)
		}
	}
	table, _ := run(t, "", 0, "drivers", "--format", "table")
	if !strings.Contains(table, "DuckDB") || strings.Contains(table, "Unavailable") == db.DuckDBAvailable {
		t.Fatal(table)
	}
	if !db.DuckDBAvailable {
		_, msg := run(t, "", 1, "ping", "--dsn", "duckdb:private_value", "--json")
		checkErrorCode(t, msg, "invalid_profile", "check_profile")
		if !strings.Contains(msg, "-tags duckdb") || strings.Contains(msg, "private_value") {
			t.Fatal(msg)
		}
	}
}
