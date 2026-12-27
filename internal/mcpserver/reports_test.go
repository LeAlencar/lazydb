package mcpserver

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func reportFixtures(t *testing.T, sql string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA", "USERPROFILE"} {
		t.Setenv(name, dir)
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(filepath.Dir(path), "reports")
	if err := os.MkdirAll(src, 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"orders": sql, "private_value": "SELECT {{invalid}}"} {
		if err := os.WriteFile(filepath.Join(src, name+".sql"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dst := filepath.Join(dir, "private_value")
	if err := os.Mkdir(dst, 0700); err != nil {
		t.Fatal(err)
	}
	return src, dst
}

func reportsPolicy(dir string) string {
	return fmt.Sprintf(`profile="reader"
mode="reports-only"
tools=["list_reports","describe_report","run_report"]
reports=["orders"]
[output]
directory=%q
formats=["csv","html","xlsx"]
max_rows=2
max_bytes=1048576
[[output.masks]]
report="orders"
columns=["secret"]
`, dir)
}

func assertEmpty(t *testing.T, dir string) {
	t.Helper()
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatalf("unexpected files %v: %v", files, err)
	}
}

func TestApprovedReports(t *testing.T) {
	src, dir := reportFixtures(t, `SELECT id, {{label:text}} AS secret, {{label:text}} AS SECRET,
		typeof({{minimum:int}}) AS kind, {{day:date}} AS day, {{month:month}} AS month
		FROM orders WHERE id >= {{minimum:int}} AND {{paid:bool}} ORDER BY id`)
	p := loadPolicy(t, reportsPolicy(dir))
	s, _ := connectPolicy(t, demo(t), 2*time.Second, p)
	assertTools(t, s, "describe_report", "list_reports", "run_report")
	deniedTool(t, s, "query")
	list, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Annotations == nil || tool.Annotations.ReadOnlyHint != (tool.Name != "run_report") || tool.InputSchema == nil || tool.OutputSchema == nil {
			t.Fatalf("missing schemas or incorrect side effect annotation: %s", tool.Name)
		}
	}
	if got := call(t, s, "list_reports", args{}, false); got != `{"reports":["orders"]}` {
		t.Fatal(got)
	}
	if got := call(t, s, "describe_report", args{"name": "orders"}, false); got != `{"name":"orders","parameters":[{"name":"label","required":true,"type":"text"},{"name":"minimum","required":true,"type":"int"},{"name":"day","required":true,"type":"date"},{"name":"month","required":true,"type":"month"},{"name":"paid","required":true,"type":"bool"}]}` {
		t.Fatal(got)
	}

	// A later edit must not change SQL or parameters on an open connection.
	if err := os.WriteFile(filepath.Join(src, "orders.sql"), []byte("SELECT 1 AS secret"), 0600); err != nil {
		t.Fatal(err)
	}
	in := args{"name": "orders", "params": []string{"minimum=102", "paid=true", "day=2024-02-29", "month=2025-01", "label=private_value' OR 1=1 --"}}
	got := call(t, s, "run_report", in, false)
	var receipt export.Summary
	if err := json.Unmarshal([]byte(got), &receipt); err != nil || len(receipt.Files) != 3 {
		t.Fatalf("invalid receipt %s: %v", got, err)
	}
	// call verifies that text and structured content agree. Allow only these
	// fields and the server-generated file IDs, even for duplicate labels.
	want, err := json.Marshal(map[string]any{
		"files": receipt.Files, "row_count": 2, "truncated": true,
		"metadata": map[string]any{
			"scope": "query_result", "completeness": "incomplete", "limit": 2,
			"max_bytes": 1048576, "output_truncated": true, "masked_columns": []int{1, 2},
		},
	})
	if err != nil || got != string(want) {
		t.Fatalf("unexpected report content %s: %v", got, err)
	}
	for i, ext := range []string{".csv", ".html", ".xlsx"} {
		id := receipt.Files[i]
		if !filepath.IsLocal(id) || filepath.Base(id) != id || filepath.Ext(id) != ext || strings.Contains(id, "orders") || strings.Contains(id, "private_value") {
			t.Fatal(id)
		}
		path := filepath.Join(dir, id)
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
			t.Fatalf("unsafe output %s: %v", id, err)
		}
		data, err := os.ReadFile(path)
		if err != nil || bytes.Contains(data, []byte("private_value")) {
			t.Fatalf("unmasked output: %v", err)
		}
		if ext == ".csv" {
			records, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
			if err != nil || len(records) != 3 || !slices.Equal(records[1], []string{"102", "[REDACTED]", "[REDACTED]", "integer", "2024-02-29", "2025-01"}) {
				t.Fatalf("unexpected CSV: %v", err)
			}
		}
	}
	if next := call(t, s, "run_report", in, false); next == got {
		t.Fatal("reused report file identifiers")
	}
}

func TestReportDenialsAndSeparateGrants(t *testing.T) {
	_, dir := reportFixtures(t, "SELECT {{n:int}} AS id, {{paid:bool}} AS secret")
	p := loadPolicy(t, reportsPolicy(dir))
	s, _ := connectPolicy(t, demo(t), time.Second, p)
	discover := loadPolicy(t, "profile='reader'\nmode='catalog'\ntools=['list_reports']\nreports=['orders']")
	other, _ := connectPolicy(t, demo(t), time.Second, discover)
	assertTools(t, other, "list_reports")
	deniedTool(t, other, "describe_report")
	deniedTool(t, other, "run_report")
	for _, name := range []string{"private_value", "Orders", "../orders", "orders.sql", ""} {
		call(t, s, "describe_report", args{"name": name}, true)
		call(t, s, "run_report", args{"name": name}, true)
	}
	for _, key := range []string{"sql", "query", "conn", "profile", "dsn", "file", "path", "directory", "csv", "format", "mask", "limit", "timeout"} {
		call(t, s, "run_report", args{"name": "orders", "params": []string{"n=3", "paid=true"}, key: "private_value"}, true)
	}
	for _, values := range []any{[]string{}, []string{"n=3"}, []string{"n=3", "paid=true", "n=4"}, []string{"n=1; SELECT private_value", "paid=true"}, []string{"n=1", "paid=1"}, []string{"n=1", "paid=true", "sql=private_value"}, args{"n": 2}, []any{3, false}} {
		call(t, s, "run_report", args{"name": "orders", "params": values}, true)
	}
	call(t, s, "list_reports", args{"conn": "private_value"}, true)
	call(t, s, "describe_report", args{"name": "orders", "sql": "private_value"}, true)
	assertEmpty(t, dir)
}

func TestApprovedReportExactAndEmpty(t *testing.T) {
	_, dir := reportFixtures(t, "SELECT NULL AS secret FROM orders WHERE id < {{end:int}} ORDER BY id")
	s, _ := connectPolicy(t, demo(t), time.Second, loadPolicy(t, reportsPolicy(dir)))
	for _, tc := range []struct {
		bound string
		count int
	}{
		{"end=103", 2}, {"end=101", 0},
	} {
		got := call(t, s, "run_report", args{"name": "orders", "params": []string{tc.bound}}, false)
		var receipt export.Summary
		if err := json.Unmarshal([]byte(got), &receipt); err != nil || receipt.RowCount != tc.count || receipt.Truncated ||
			receipt.Metadata == nil || receipt.Metadata.Limit != 2 || receipt.Metadata.OutputTruncated ||
			receipt.Metadata.Completeness != "complete" || !slices.Equal(receipt.Metadata.MaskedColumns, []int{0}) {
			t.Fatalf("unexpected exact or empty receipt %s: %v", got, err)
		}
	}
}

func TestInvalidReportPolicy(t *testing.T) {
	src, dir := reportFixtures(t, "SELECT 1 AS secret")
	base := reportsPolicy(dir)
	for old, replace := range map[string]string{
		`reports=["orders"]`: `reports=[]`, `"run_report"`: `"query"`, `"list_reports","describe_report","run_report"`: `"list_reports"`,
		`max_rows=2`: `max_rows=0`, `max_bytes=1048576`: `max_bytes=268435457`, `columns=["secret"]`: `columns=[]`,
		`report="orders"`: `report="private_value"`, `formats=["csv","html","xlsx"]`: `formats=["csv","csv"]`,
		fmt.Sprintf("directory=%q", dir): `directory="../private_value"`,
	} {
		if _, err := LoadPolicy(writePolicy(t, strings.Replace(base, old, replace, 1))); err != errPolicy {
			t.Fatalf("accepted %s: %v", replace, err)
		}
	}
	for _, cut := range []string{"[output]", "[[output.masks]]"} {
		if _, err := LoadPolicy(writePolicy(t, strings.Split(base, cut)[0])); err != errPolicy {
			t.Fatalf("accepted missing %s", cut)
		}
	}
	b := demo(t)
	reject := func(body string) {
		t.Helper()
		var out bytes.Buffer
		err := Serve(t.Context(), b, "test", time.Second, strings.NewReader(""), &out, loadPolicy(t, body))
		if err != errPolicy || out.Len() != 0 {
			t.Fatalf("expected safe startup failure: %s %v", out.String(), err)
		}
	}
	reject(reportsPolicy(filepath.Join(dir, "missing")))
	if runtime.GOOS != "windows" {
		link := filepath.Join(filepath.Dir(dir), "link")
		if err := os.Symlink(dir, link); err != nil {
			t.Fatal(err)
		}
		reject(reportsPolicy(link))
		if err := os.Chmod(dir, 0755); err != nil {
			t.Fatal(err)
		}
		reject(base)
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	reject(strings.ReplaceAll(base, `"orders"`, `"private_value"`))
	reject(strings.ReplaceAll(base, `"orders"`, `"missing"`))
	if err := os.WriteFile(filepath.Join(src, "orders.sql"), []byte("SET ROLE private_value"), 0600); err != nil {
		t.Fatal(err)
	}
	reject(base)
	assertEmpty(t, dir)
}

func TestReportFailureCleanup(t *testing.T) {
	for _, tc := range []struct {
		name, sql string
		budget    int
	}{
		{"missing mask", "SELECT 1 AS unexpected WHERE 0", 1048576},
		{"byte limit", "SELECT 1 AS secret, 1 AS number", 80},
		{"driver error", "SELECT private_value AS secret", 1048576},
		{"multiple statements", "SELECT 1 AS secret; SELECT 2", 1048576},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, dir := reportFixtures(t, tc.sql)
			p := loadPolicy(t, strings.Replace(reportsPolicy(dir), "1048576", fmt.Sprint(tc.budget), 1))
			s, _ := connectPolicy(t, demo(t), time.Second, p)
			call(t, s, "run_report", args{"name": "orders"}, true)
			assertEmpty(t, dir)
		})
	}
}

func TestReportCancellation(t *testing.T) {
	for _, mode := range []string{"request", "shutdown", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			_, dir := reportFixtures(t, `WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n < 1000000000)
				SELECT sum(n) AS secret FROM seq`)
			timeout := 5 * time.Second
			if mode == "timeout" {
				timeout = 250 * time.Millisecond
			}
			s, stop := connectPolicy(t, demo(t), timeout, loadPolicy(t, reportsPolicy(dir)))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "run_report", Arguments: args{"name": "orders"}})
				if mode == "timeout" && (err != nil || !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "timed out")) {
					t.Errorf("timeout: %v, %v", res, err)
				}
			}()
			waitForFiles(t, dir, 3)
			switch mode {
			case "request":
				cancel()
			case "shutdown":
				stop()
			}
			<-done
			waitForFiles(t, dir, 0)
		})
	}
}

func waitForFiles(t *testing.T, dir string, count int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		files, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == count {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("got %d files, want %d", len(files), count)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
