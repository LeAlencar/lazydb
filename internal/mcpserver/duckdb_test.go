//go:build duckdb && cgo && (((linux || darwin) && (amd64 || arm64)) || (windows && amd64))

package mcpserver

import (
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/db/duckdbtest"
)

func TestDuckDBStdio(t *testing.T) {
	dsn, _ := duckdbtest.File(t)
	b, err := db.Open(t.Context(), dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	session, _ := connect(t, b, 2*time.Second)
	if got := call(t, session, "ping", args{}, false); got != `{"driver":"duckdb","schema":"main"}` {
		t.Fatal(got)
	}
	if got := call(t, session, "describe", args{"table": "items"}, false); !strings.Contains(got, "DECIMAL(20,3)") {
		t.Fatal(got)
	}
	for _, q := range []string{"SELECT * FROM read_text('private_value')", "WITH x AS (SELECT 1) DELETE FROM items", "SELECT 1; SELECT private_value"} {
		call(t, session, "query", args{"sql": q}, true)
	}
	policy := loadPolicy(t, queryGrant+"limits.max_rows=1\nlimits.max_bytes=512\n")
	limited, _ := connectPolicy(t, b, 2*time.Second, policy)
	assertTools(t, limited, "query")
	const query = "SELECT label FROM items ORDER BY id"
	checkToolError(t, limited, "query", args{"sql": query, "limit": 3}, "invalid_input", "correct_input")
	got := call(t, limited, "query", args{"sql": query}, false)
	if !strings.Contains(got, `"rows":[[null]]`) || !strings.Contains(got, `"truncated":true`) {
		t.Fatal(got)
	}
	call(t, limited, "query", args{"sql": "SELECT repeat('x', 600)"}, true)
}
