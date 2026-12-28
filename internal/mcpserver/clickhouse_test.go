package mcpserver

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/db"
)

func TestClickHouseStdio(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("readonly") != "1" {
			t.Error("missing read-only flag")
		}
		sql, _ := io.ReadAll(r.Body)
		switch string(sql) {
		case "SELECT currentDatabase(), getSetting('readonly')":
			fmt.Fprintln(w, `["database","readonly"]
["String","UInt64"]
["Analytics","1"]`)
		case "SELECT id FROM t":
			fmt.Fprintln(w, `["id"]
["Nullable(UInt64)"]
[null]
["2"]`)
		default:
			t.Error("unexpected statement")
			http.Error(w, "private_value", http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	b, err := db.Open(t.Context(), "clickhouse://reader:private_value@"+server.Listener.Addr().String()+"/Analytics?tls=false", true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	s, _ := connect(t, b, time.Second)
	if ping := call(t, s, "ping", nil, false); ping != `{"driver":"clickhouse","schema":"Analytics"}` {
		t.Fatal(ping)
	}
	got := call(t, s, "query", args{"sql": "SELECT id FROM t", "limit": 1}, false)
	if got != `{"columns":["id"],"row_count":1,"rows":[[null]],"truncated":true}` {
		t.Fatal(got)
	}
	for _, statement := range []string{"SELECT 1 SETTINGS readonly=0", "WITH 1 AS a SELECT a", "SELECT 1; DROP TABLE t"} {
		call(t, s, "query", args{"sql": statement}, true)
	}
	if msg := call(t, s, "query", args{"sql": "SELECT id FROM t ORDER BY id", "page": true}, true); !strings.Contains(msg, "ClickHouse") {
		t.Fatal(msg)
	}
}
