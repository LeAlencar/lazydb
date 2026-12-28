package cli

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClickHouseCLI(t *testing.T) {
	isolatedCLI(t)
	for _, command := range []string{"drivers", "--help"} {
		out, _ := run(t, "", 0, command, "--json")
		if !strings.Contains(out, `"id":"clickhouse"`) || !strings.Contains(out, `"port":8443`) || !strings.Contains(out, "readonly=1") {
			t.Fatalf("incomplete %s discovery", command)
		}
	}
	t.Setenv("LAZYDB_DSN", "clickhouse://reader:private@host:bad/db")
	_, msg := run(t, "", 1, "ping", "--json")
	checkErrorCode(t, msg, "invalid_profile", "check_profile")
	if strings.Contains(msg, "private") {
		t.Fatal("disclosed URL")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		query, _ := io.ReadAll(req.Body)
		switch {
		case strings.Contains(string(query), "currentDatabase()"):
			fmt.Fprintln(w, `["database","readonly"]
["String","UInt64"]
["Analytics","1"]`)
		case strings.Contains(string(query), "lazydb_missing_91"):
			w.Header().Set("X-ClickHouse-Exception-Code", "60")
			http.Error(w, "private", http.StatusNotFound)
		case strings.Contains(string(query), "UNION ALL"):
			fmt.Fprintln(w, `["sample_id","memo"]
["UInt64","Nullable(String)"]
["42",null]
["42",null]`)
		default:
			http.Error(w, "private", http.StatusForbidden)
		}
	}))
	defer server.Close()
	t.Setenv("LAZYDB_DSN", "clickhouse://reader:private@"+server.Listener.Addr().String()+"/Analytics?tls=false")
	checkPing(t, "clickhouse")
	checkSelect(t, "clickhouse")
	_, msg = run(t, "SELECT * FROM lazydb_missing_91", 1, "query", "--json")
	if !strings.Contains(msg, `"category":"missing_object"`) || strings.Contains(msg, "private") || strings.Contains(msg, "lazydb_missing_91") {
		t.Fatal("expected a safe ClickHouse exception diagnostic")
	}
	_, msg = run(t, "SELECT secret", 1, "query", "--json")
	checkErrorCode(t, msg, "permission_denied", "check_permissions")
	if strings.Contains(msg, "private") || strings.Contains(msg, "secret") {
		t.Fatal("disclosed query or response")
	}
	_, msg = run(t, "DELETE FROM t", 1, "query", "--json")
	checkErrorCode(t, msg, "invalid_input", "correct_input")
	_, msg = run(t, "SELECT id FROM t ORDER BY id", 1, "query", "--page", "--limit", "1", "--json")
	if !strings.Contains(msg, "ClickHouse") {
		t.Error("missing paging guidance")
	}
}
