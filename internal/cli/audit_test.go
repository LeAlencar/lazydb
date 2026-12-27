package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/audit"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

// Never append test operations to the developer's audit log.
func TestMain(m *testing.M) {
	os.Unsetenv(audit.Environment)
	m.Run()
}

func TestAuditCLI(t *testing.T) {
	isolatedCLI(t)
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv(audit.Environment, dir)
	t.Setenv("PRIVATE_FIXTURE_URL", db.DemoDSN)
	run(t, "", 0, "connections", "add", "private_profile", "--env", "PRIVATE_FIXTURE_URL")
	run(t, "", 0, "clients", "add", "private_client", "--profile", "private_profile")
	run(t, "", 0, "query", "SELECT 'private_row' AS private_column FROM orders", "--conn", "private_profile", "--limit", "2")
	run(t, "", 1, "query", "SELECT * FROM private_table", "--conn", "private_profile")
	run(t, "", 0, "mcp", "--conn", "private_profile")
	run(t, "", 0, "--demo", "context", "main", "--limit", "1")
	run(t, "", 0, "--demo", "join", "orders", "customers")
	saveReportSQL(t, "private_report", "SELECT {{private_param:text}} FROM orders")
	run(t, "", 0, "--demo", "report", "run", "private_report", "--param", "private_param=private_value",
		"--csv", filepath.Join(t.TempDir(), "private.csv"), "--limit", "3")
	run(t, "", 1, "ping", "--dsn", "postgres://private_user:private_password@private_host:badport/private_db")
	run(t, "", 2, "private_unknown_command")
	run(t, "", 2, "query", "--limit", "private_bad_flag")
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("private invalid config"), 0600); err != nil {
		t.Fatal(err)
	}
	run(t, `[{"private_key":"private_data"},{"private_key":3}]`, 0, "render", "--limit", "1")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out, stderr bytes.Buffer
	if code := Run(ctx, "test", []string{"--demo", "query", "SELECT 1"}, nil, &out, &stderr); code != 1 {
		t.Fatal("expected cancellation", code)
	}
	run(t, "", 1, "--demo", "query", "SELECT 1", "--timeout", "1ns")

	raw, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"private", "select", "orders", "customers", "postgres", "main", "badport"} {
		if strings.Contains(strings.ToLower(string(raw)), forbidden) {
			t.Fatalf("audit log contains %q", forbidden)
		}
	}
	type event struct {
		Source, Action, Profile, Status string
		Count                           int
		Truncated                       bool
	}
	lines := bytes.Split(bytes.TrimSpace(raw), []byte("\n"))
	var first event
	if json.Unmarshal(lines[0], &first) != nil || !strings.HasPrefix(first.Profile, "profile:") {
		t.Fatal("missing profile identifier")
	}
	want := []event{
		{"cli", "connections add", first.Profile, "ok", 0, false},
		{"cli", "clients add", "none", "ok", 0, false},
		{"cli", "query", first.Profile, "ok", 2, true},
		{"cli", "query", first.Profile, "error", 0, false},
		{"cli", "mcp", first.Profile, "ok", 0, false},
		{"cli", "context", "demo", "ok", 1, true},
		{"cli", "join", "demo", "ok", 1, false},
		{"cli", "report run", "demo", "ok", 3, true},
		{"cli", "ping", "direct", "error", 0, false},
		{"cli", "unknown", "none", "error", 0, false},
		{"cli", "query", "direct", "error", 0, false},
		{"cli", "render", "none", "ok", 1, true},
		{"cli", "query", "demo", "cancelled", 0, false},
		{"cli", "query", "demo", "timeout", 0, false},
	}
	if len(lines) != len(want) {
		t.Fatalf("got %d records, want %d", len(lines), len(want))
	}
	for i, line := range lines {
		var got event
		if err := json.Unmarshal(line, &got); err != nil || got != want[i] {
			t.Errorf("got %s, want %+v", line, want[i])
		}
	}
}

func TestAuditProfileImport(t *testing.T) {
	isolatedCLI(t)
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv(audit.Environment, dir)
	const raw = `{"version":1,"profiles":[{"name":"private","env":"PRIVATE_URL"}]}`
	run(t, raw, 0, "connections", "import", "-f", "-", "--dry-run")
	run(t, raw+"x", 2, "connections", "import", "-f", "-", "--dry-run")
	run(t, raw, 2, "connections", "import", "--private", "--dry-run")
	run(t, raw, 2, "connections", "import", "-f", "--dry-run", "--apply")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("dry run created an audit directory")
	}
	run(t, raw, 0, "connections", "import", "-f", "-", "--apply")
	data, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil || !json.Valid(data) || strings.Contains(strings.ToLower(string(data)), "private") ||
		!bytes.Contains(data, []byte(`"action":"connections import","profile":"none"`)) ||
		!bytes.Contains(data, []byte(`"status":"ok","count":1`)) {
		t.Fatal("missing or unsafe import audit event", err)
	}
}

func TestAuditStatsAndPages(t *testing.T) {
	isolatedCLI(t)
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv(audit.Environment, dir)
	run(t, "", 0, "--demo", "query", "SELECT id FROM orders ORDER BY id", "--page", "--limit", "1")
	run(t, "", 0, "--demo", "stats", "query", "SELECT id FROM orders", "--limit", "2")
	data, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
	if len(lines) != 2 || !bytes.Contains(lines[0], []byte(`"count":1,"truncated":true`)) || !bytes.Contains(lines[1], []byte(`"action":"stats query"`)) || !bytes.Contains(lines[1], []byte(`"count":2,"truncated":true`)) {
		t.Fatal("missing audit counts")
	}
}

func TestClientAliasAuditAndPageScope(t *testing.T) {
	reportMaskProfiles(t) // The clients share a URL and use different saved names.
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv(audit.Environment, dir)
	const sql = "SELECT id FROM orders ORDER BY id"
	out, _ := run(t, sql, 0, "--conn", "acme/prod", "query", "--page", "--limit", "1")
	var page struct {
		Next string `json:"next_page_token"`
	}
	if json.Unmarshal([]byte(out), &page) != nil || page.Next == "" {
		t.Fatal("expected a continuation token")
	}
	run(t, sql, 0, "--conn", "reader", "query", "--page-token", page.Next)
	runDoctor(t, "", "--ping", "--conn", "acme/prod")
	run(t, "", 0, "mcp", "--conn", "acme/prod")
	t.Setenv("MASK_TEST_URL", "")
	run(t, "", 2, "--conn", "acme/prod", "ping")
	t.Setenv("MASK_TEST_URL", db.DemoDSN)
	run(t, sql, 1, "--conn", "beta/prod", "query", "--page-token", page.Next)

	raw, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var profiles []string
	for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
		var event struct{ Profile string }
		if json.Unmarshal(line, &event) != nil || !strings.HasPrefix(event.Profile, "profile:") {
			t.Fatal("missing profile identifier")
		}
		profiles = append(profiles, event.Profile)
	}
	if len(profiles) != 6 || profiles[5] == profiles[1] {
		t.Fatal("audit did not distinguish different saved profiles")
	}
	for _, id := range profiles[:5] {
		if id != profiles[1] {
			t.Fatal("alias changed audit identity")
		}
	}
}
