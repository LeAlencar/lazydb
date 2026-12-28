package db

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/errcode"
)

const clickHousePing = `["database","readonly"]
["String","UInt64"]
["Analytics","1"]
`

func clickHouseTestDSN(server *httptest.Server) string {
	return "clickhouse://reader:s%23ecret@" + server.Listener.Addr().String() + "/Analytics?tls=false"
}

func TestClickHouseConnection(t *testing.T) {
	for _, tc := range []struct{ dsn, endpoint string }{
		{"clickhouse://reader@analytics/Example", "https://analytics:8443/"},
		{"clickhouse://reader@analytics/Example?tls=false", "http://analytics:8123/"},
		{"clickhouse://reader@[::1]:9443/Example?tls=true", "https://[::1]:9443/"},
	} {
		b, err := clickHouseConfig(tc.dsn)
		if err != nil || b.endpoint.String() != tc.endpoint || b.Database() != "Example" {
			t.Fatalf("bad configuration for %s", tc.dsn)
		}
	}
	for _, dsn := range []string{
		"clickhouse://reader:private@host:bad/db", "clickhouse://reader:private@host:0/db",
		"clickhouse://reader:private@host:65536/db", "clickhouse://reader:private@host/db/more",
		"clickhouse://reader:private@host/db#fragment", "clickhouse://reader:private@host",
		"clickhouse://host/db", "clickhouse://reader:private@/db", "clickhouse://reader:private@host/db?tls=off",
		"clickhouse://reader:private@host/db?readonly=0", "clickhouse://reader:private@host/db?tls=false&tls=true",
	} {
		if _, err := Open(t.Context(), dsn, false); errcode.Classify(err, errcode.Failed) != errcode.InvalidProfile || strings.Contains(err.Error(), "private") {
			t.Fatal("invalid ClickHouse URL accepted or disclosed")
		}
	}
	for _, mode := range []string{"redirect", "permission", "database", "readonly"} {
		t.Run(mode, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/" {
					t.Error("followed a redirect")
				}
				switch mode {
				case "redirect":
					http.Redirect(w, r, "/private", http.StatusTemporaryRedirect)
				case "permission":
					http.Error(w, "private", http.StatusForbidden)
				case "database":
					io.WriteString(w, strings.ReplaceAll(clickHousePing, "Analytics", "private"))
				case "readonly":
					io.WriteString(w, strings.ReplaceAll(clickHousePing, `"1"`, `"0"`))
				}
			}))
			defer server.Close()
			_, err := Open(t.Context(), clickHouseTestDSN(server), true)
			if err == nil || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "ecret") {
				t.Fatal("unexpected open success or leaked diagnostics")
			}
			if mode == "permission" && errcode.Classify(err, errcode.Failed) != errcode.PermissionDenied {
				t.Fatal("permission error misclassified")
			}
		})
	}
}

func TestClickHouseStatements(t *testing.T) {
	for _, q := range []string{
		" SELECT 1; -- tail", "/* first */ sElEcT 'SETTINGS', 'a;''b', \"a;b\"", "SELECT 'a\\';b'",
		"SELECT number FROM numbers(5) UNION ALL SELECT 4", "SELECT " + clickHouseQuote("x;\\`y") + " FROM t",
	} {
		if !clickHouseSelect(q) {
			t.Errorf("rejected %q", q)
		}
	}
	// Even the TUI's normally writable path must fail before any I/O.
	b := &clickHouseBackend{}
	for _, q := range []string{
		"", "/* empty */", "SELECTED", "; SELECT 1", "SELECT 1; /*x*/ SELECT 2", "SELECT 1;;", "SELECT 1; DROP TABLE t",
		"BEGIN", "COMMIT", "ROLLBACK", "DELETE FROM t", "INSERT INTO t VALUES(1)", "SET readonly=0",
		"WITH x AS (SELECT 1) SELECT * FROM x", "SELECT * FROM t FOR UPDATE", "SELECT * FROM t FOR SHARE",
		"SELECT 1 INTO OUTFILE 'file'", "SELECT 1 FORMAT CSV", "SELECT 1 SeTtInGs readonly=0",
		"SELECT 1 GROUP BY number WITH TOTALS", "SELECT '\\'", "SELECT 1 /*", "SELECT 1\x00", "SELECT \xff",
	} {
		if _, err := b.ExecuteQuery(t.Context(), q); errcode.Classify(err, errcode.Failed) != errcode.InvalidInput {
			t.Errorf("accepted %q", q)
		}
	}
	if err := EditCell(t.Context(), b, "a", "b", nil, 0, 0, nil); err == nil {
		t.Error("ClickHouse editing should be disabled")
	}
}

func TestClickHouseResult(t *testing.T) {
	const response = `["id","amount","id","memo","empty","tags","metrics","when","uuid"]
["UInt64","Nullable(Decimal(38, 5))","LowCardinality(Nullable(String))","String","String","Array(String)","Map(String, UInt8)","DateTime64(3, 'UTC')","UUID"]
["18446744073709551615",100000000000000000.00001,null,"NULL","",["a","b"],{"n":2},"2026-02-03 01:02:03.123","00000000-0000-0000-0000-000000000001"]
["2",null,"","text","",[],{},"2026-02-03 01:02:03.123","00000000-0000-0000-0000-000000000002"]
`
	for _, limit := range []int{0, 1, 2, 3} {
		r, err := scanClickHouse(t.Context(), strings.NewReader(response), readOptions{limit: limit})
		if err != nil || len(r.Rows) != min(limit, 2) || r.Truncated != (limit < 2) || r.Columns[0] != r.Columns[2] ||
			!slices.Equal(r.Numeric, []bool{true, true, false, false, false, false, false, false, false}) {
			t.Fatalf("limit %d: %+v, %v", limit, r, err)
		}
		if limit > 0 && (!slices.Equal(r.Rows[0], []string{"18446744073709551615", "100000000000000000.00001", "", "NULL", "", `["a","b"]`, `{"n":2}`, "2026-02-03 01:02:03.123", "00000000-0000-0000-0000-000000000001"}) ||
			!r.IsNull(0, 2) || r.IsNull(0, 3) || r.IsNull(0, 4)) {
			t.Fatalf("unexpected row: %+v", r)
		}
	}
	for _, response := range []string{"", "[]\n[]\n", "[\"x\"]\n[]\n", clickHousePing + "[1]\n", clickHousePing + "Code: private\n", clickHousePing + "[\"private"} {
		if _, err := scanClickHouse(t.Context(), strings.NewReader(response), readOptions{limit: 1}); err == nil || strings.Contains(err.Error(), "private") {
			t.Error("invalid result or late streaming error accepted or disclosed")
		}
	}
}

func TestClickHouseBrowseAndStream(t *testing.T) {
	const target = "O'Brien_%\\N\t雪"
	const table = "Event\\`Log"
	const quoted = "`Analytics`.`Event\\\\\\`Log`"
	ctx := t.Context()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		q := r.URL.Query()
		if !ok || user != "reader" || pass != "s#ecret" || r.Method != "POST" || q.Get("readonly") != "1" || q.Get("database") != "Analytics" || q.Get("default_format") != "JSONCompactEachRowWithNamesAndTypes" ||
			strings.Contains(r.URL.String(), "ecret") || q.Has("param_p1") {
			t.Error("unexpected ClickHouse request or URL contents")
		}
		var statement string
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Error(err)
				return
			}
			statement = r.FormValue("query")
		} else {
			body, _ := io.ReadAll(r.Body)
			statement = string(body)
		}
		switch {
		case strings.Contains(statement, "currentDatabase()"):
			io.WriteString(w, clickHousePing)
		case strings.Contains(statement, "FROM system.databases"):
			io.WriteString(w, `["name"]
["String"]
["Analytics"]
`)
		case strings.Contains(statement, "FROM system.tables"):
			if r.FormValue("param_p1") != "Analytics" {
				t.Error("missing schema parameter")
			}
			io.WriteString(w, `["database","name","engine"]
["String","String","String"]
["Analytics","Events","MergeTree"]
["Analytics","Recent","MaterializedView"]
`)
		case strings.Contains(statement, "FROM system.columns"):
			if r.FormValue("param_p1") != "Analytics" || r.FormValue("param_p2") != "Event\\\\`Log" {
				t.Error("missing column parameters")
			}
			io.WriteString(w, `["name","type","default_expression"]
["String","String","String"]
["id","UInt64",""]
["text","LowCardinality(Nullable(String))","'abc'"]
`)
		case strings.Contains(statement, quoted):
			if !strings.Contains(statement, "position(`text`, {p1:String}) > 0") || strings.Contains(statement, "O'Brien") || r.FormValue("param_p1") != "O'Brien_%\\\\N\\t雪" {
				t.Error("expected bound literal substring")
			}
			if !strings.HasSuffix(statement, "ORDER BY `id` DESC LIMIT 2 OFFSET 1") {
				t.Errorf("unexpected page: %s", statement)
			}
			io.WriteString(w, `["id","text"]
["UInt64","String"]
["2","example"]
["1","example"]
`)
		case statement == "SELECT number FROM numbers(1100)":
			fmt.Fprint(w, "[\"number\"]\n[\"UInt64\"]\n"+strings.Repeat("[1]\n", 1100))
		default:
			t.Errorf("unexpected ClickHouse query: %q", statement)
		}
	}))
	defer server.Close()
	b, err := Open(ctx, clickHouseTestDSN(server), false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.Driver() != "clickhouse" || b.Host() != "127.0.0.1" || b.DefaultSchema() != "Analytics" {
		t.Fatal("incorrect identity")
	}
	if names, err := b.ListSchemas(ctx); err != nil || !slices.Equal(names, []string{"Analytics"}) {
		t.Fatal(names, err)
	}
	if tables, err := b.ListTables(ctx, "Analytics"); err != nil || len(tables) != 2 || tables[0].IsView || !tables[1].IsView {
		t.Fatal(tables, err)
	}
	cols, err := b.DescribeTable(ctx, "Analytics", table)
	if err != nil || len(cols) != 2 || cols[0].IsPrimary || !cols[1].IsNullable || cols[1].Default != "'abc'" {
		t.Fatal(cols, err)
	}
	view := TableQuery{Sort: "id", Desc: true, Filters: []Filter{{Column: "text", Op: OpContains, Value: target}}}
	page, err := view.BrowsePage(ctx, b, "Analytics", table, cols, 1, 1, PageCursor{})
	if err != nil || !page.Truncated || len(page.Rows) != 1 || page.Rows[0][0] != "2" {
		t.Fatal(page, err)
	}
	const statement = "SELECT number FROM numbers(1100)"
	count := 0
	r, err := b.ExecuteBatches(ctx, statement, func(q *QueryResult) error { count += len(q.Rows); return nil })
	if err != nil || count == 0 || count+len(r.Rows) != interactiveLimit || !r.Truncated {
		t.Fatal(count, r, err)
	}
	count = 0
	more, err := StreamRead(ctx, b, statement, 300, func(q *QueryResult) error { count += len(q.Rows); return nil })
	if err != nil || !more || count != 300 {
		t.Fatal(count, more, err)
	}
	stop := errors.New("stop")
	if _, err := StreamRead(ctx, b, statement, 0, func(*QueryResult) error { return stop }); !errors.Is(err, stop) {
		t.Fatal(err)
	}
}

func TestClickHouseCancellation(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		duration := 2 * time.Second
		if timeout {
			duration = 200 * time.Millisecond
		}
		ctx, cancel := context.WithTimeout(t.Context(), duration)
		closed := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)
			io.WriteString(w, clickHousePing)
			w.(http.Flusher).Flush()
			if !timeout {
				cancel()
			}
			<-r.Context().Done()
			close(closed)
		}))
		b, err := clickHouseConfig(clickHouseTestDSN(server))
		if err != nil {
			t.Fatal(err)
		}
		b.client = server.Client()
		_, err = b.ReadQuery(ctx, "SELECT 1", 10)
		want := context.Canceled
		if timeout {
			want = context.DeadlineExceeded
		}
		cancel()
		if !errors.Is(err, want) {
			t.Errorf("got %v, want %v", err, want)
		}
		select {
		case <-closed:
		case <-time.After(2 * time.Second):
			t.Error("HTTP request did not stop")
		}
		server.Close()
	}
}
