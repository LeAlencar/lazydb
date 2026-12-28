package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/config"
)

const opSelectionFixture = `{"version":1,"vault":"v2","profiles":[
	{"name":"orders","item":"i1","fields":{"driver":"postgres","host_field":"h2","password_field":"p1"},"production":true},
	{"name":"archive","item":"i2","url_field":"f2"}
]}`

func fakeOPList(t *testing.T) string {
	t.Helper()
	isolatedCLI(t)
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake executable")
	}
	dir, err := filepath.Abs("../opmeta/testdata")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("PATH", dir)
	t.Setenv("LAZYDB_FAKE_LOG", log)
	t.Setenv("LAZYDB_FAKE_MODE", "")
	return log
}

func TestOPListScopedChoices(t *testing.T) {
	log := fakeOPList(t)
	doc := readCommandHelp(t, "connections op-list")
	tooMany := []string{"connections", "op-list", "v2", "fields"}
	for i := range maxOPItems + 1 {
		tooMany = append(tooMany, "i"+strconv.Itoa(i))
	}
	run(t, "", 2, tooMany...)
	for _, args := range [][]string{
		{}, {"v2"}, {"", "databases"}, {"--", "--bad", "databases"}, {"v2", "all"},
		{"v2", "fields"}, {"v2", "fields", ""}, {"v2", "fields", "i1", "I1"},
		{"v2", "fields", "i1", "bad/id"}, {"v2", "databases", "i1"},
		{"v2", "databases", "--apply"}, {"v2", "databases", "--format", "csv"},
		{"v2", "databases", "--json", "--json"}, {"v2", "databases", "--json=do_not_emit"},
		{"v2", "fields", "i1", "--demo=false"}, {"v2", "fields", "i1", "--conn", "do_not_emit"},
	} {
		_, msg := run(t, "", 2, append([]string{"connections", "op-list"}, args...)...)
		if strings.Contains(msg, "do_not_emit") {
			t.Fatal("unsafe usage error")
		}
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("lookup before explicit valid selection")
	}
	items, _ := run(t, "", 0, "connections", "op-list", "v2", "databases", "--json")
	fields, _ := run(t, "", 0, "connections", "op-list", "v2", "fields", "i1", "i2", "--json")
	table, _ := run(t, "", 0, "connections", "op-list", "v2", "fields", "i1", "--format", "table")
	checkHelpSchema(t, doc.Forms[0].Result, items, true)
	checkHelpSchema(t, doc.Forms[0].Result, fields, true)
	if strings.Count(items, "Warehouse") != 2 || !strings.Contains(items, `"item":"i3","label":"i3"`) ||
		strings.Count(fields, "Server") != 2 || !strings.Contains(fields, `"item":"i2","field":"f2","label":"database_url"`) ||
		!strings.Contains(table, "h2") || !strings.Contains(table, "p1") {
		t.Fatal("expected distinct IDs even with ambiguous or unsafe labels")
	}
	for _, secret := range []string{"do_not_emit", "op://", "postgres://", "\x1b", "value", "reference"} {
		if strings.Contains(items+fields+table, secret) {
			t.Fatal("metadata exposed provider data")
		}
	}
	calls, err := os.ReadFile(log)
	if err != nil || string(calls) != "item list --vault v2 --categories Database --format=json\n"+
		"item get i1 --vault v2 --format=json\nitem get i2 --vault v2 --format=json\nitem get i1 --vault v2 --format=json\n" {
		t.Fatal("unexpected lookup or credential read")
	}
}

func TestOPListFailures(t *testing.T) {
	fakeOPList(t)
	for _, mode := range []string{"locked", "broken", "ambiguous", "flood"} {
		t.Setenv("LAZYDB_FAKE_MODE", mode)
		_, msg := run(t, "", 1, "connections", "op-list", "v2", "databases", "--json")
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "do_not_emit") {
			t.Fatal("unsafe provider error")
		}
	}
	t.Setenv("LAZYDB_FAKE_MODE", "")
	// A later lookup failure must not publish an incomplete list.
	run(t, "", 1, "connections", "op-list", "v2", "fields", "i1", "other")
	t.Setenv("LAZYDB_FAKE_MODE", "slow")
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	var out, stderr bytes.Buffer
	code := Run(ctx, "test", []string{"connections", "op-list", "v2", "fields", "i2", "--json"}, nil, &out, &stderr)
	if code != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), `"code":"timeout"`) {
		t.Fatal("lookup ignored caller deadline")
	}
	t.Setenv("PATH", t.TempDir())
	_, msg := run(t, "", 1, "connections", "op-list", "v2", "databases")
	if !strings.Contains(msg, "op CLI not found") {
		t.Fatal("missing CLI not reported")
	}
}

func TestOPBatchReviewAndApply(t *testing.T) {
	log := fakeOPList(t)
	cfg := &config.Config{
		Connections: []config.Connection{{Name: "current", Env: "CURRENT_URL"}},
		Clients:     []config.Client{{Name: "North", Profiles: []string{"current"}}},
		History:     true,
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	before := readProfileConfig(t)
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv("LAZYDB_AUDIT_DIR", dir)
	selection := strings.Replace(opSelectionFixture, `"production":true`, `"production":true,"client":"North"`, 1)
	args := []string{"connections", "import-op", "-f", "-"}
	dry := append(args, "--dry-run")
	out, _ := run(t, selection, 0, dry...)
	table, _ := run(t, selection, 0, append(dry, "--format", "table")...)
	var plan opImportResult
	if json.Unmarshal([]byte(out), &plan) != nil || !plan.DryRun || len(plan.ReviewID) != 64 || plan.Count != 2 || plan.Conflicts != 0 ||
		len(plan.Profiles) != 2 || plan.Profiles[0].Client != "North" || !plan.Profiles[0].Production ||
		plan.Profiles[0].Driver != "postgres" || plan.Profiles[1].Driver != "from_url" ||
		!strings.Contains(table, "North") || !strings.Contains(table, "--review-id "+plan.ReviewID) || readProfileConfig(t) != before {
		t.Fatal("incomplete or destructive review")
	}
	form := readCommandHelp(t, "connections import-op").Forms[0]
	checkHelpSchema(t, form.Result, out, true)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("review created an audit directory")
	}
	apply := append(args, "--apply", "--review-id", plan.ReviewID)
	for _, change := range [][2]string{
		{"v2", "v3"}, {"i2", "i3"}, {"f2", "other"}, {"h2", "h1"}, {"postgres", "mysql"}, {"true", "false"}, {"orders", "new"},
	} {
		run(t, strings.Replace(selection, change[0], change[1], 1), 2, apply...)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stdout, stderr bytes.Buffer
	if Run(ctx, "test", apply, strings.NewReader(selection), &stdout, &stderr) != 1 || stdout.Len() != 0 || readProfileConfig(t) != before {
		t.Fatal("canceled or changed plan saved profiles")
	}
	cfg.Connections = append(cfg.Connections, config.Connection{Name: "extra", Env: "EXTRA_URL"})
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	run(t, selection, 2, apply...)
	cfg.Connections = cfg.Connections[:1]
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	receipt, _ := run(t, selection, 0, apply...)
	if receipt != strings.Replace(out, `"dry_run":true`, `"dry_run":false`, 1) {
		t.Fatal("receipt changed")
	}
	after := readProfileConfig(t)
	run(t, selection, 2, apply...)
	saved, err := config.Load()
	if err != nil || !saved.History || saved.ActiveConnIndex != 0 || len(saved.Connections) != 3 ||
		saved.Connections[0] != cfg.Connections[0] || !slices.Equal(saved.Clients[0].Profiles, []string{"current", "orders"}) ||
		saved.Connections[2].SecretRef != "op://v2/i2/f2" || readProfileConfig(t) != after {
		t.Fatal("wrong profiles or memberships saved")
	}
	c := saved.Connections[1]
	m := c.OPFields
	if c.DSN() != "" || !c.Production || m.Item != "op://v2/i1" || m.Driver != "postgres" || m.PasswordField != "p1" ||
		m.HostField != "h2" || m.UsernameField != "username" || m.DatabaseField != "database" || m.PortField != "" {
		t.Fatal("wrong field mapping")
	}
	data, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil || !bytes.Contains(data, []byte(`"action":"connections import-op","profile":"none"`)) ||
		!bytes.Contains(data, []byte(`"status":"ok","count":2`)) {
		t.Fatal("missing audit count")
	}
	for _, secret := range []string{"op://", "v2", "password_field", "CURRENT_URL", "host_field", "do_not_emit"} {
		if strings.Contains(out+table+receipt+string(data), secret) {
			t.Fatal("review disclosed private input")
		}
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("offline plan called a provider")
	}
}

func TestOPBatchConflictReview(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("PATH", t.TempDir())
	run(t, "", 0, "connections", "add", "saved", "--env", "SAVED_URL")
	before := readProfileConfig(t)
	const selection = `{"version":1,"vault":"v2","profiles":[
		{"name":"new","item":"i1","url_field":"url"},
		{"name":"new","item":"i2","url_field":"url"},
		{"name":"other","item":"I1","url_field":"url"},
		{"name":"saved","item":"i3","fields":{"driver":"mysql"}},
		{"name":"missing","item":"i4","url_field":"url","client":"Unknown"}
	]}`
	out, _ := run(t, selection, 0, "connections", "import-op", "-f", "-", "--dry-run")
	var result opImportResult
	if json.Unmarshal([]byte(out), &result) != nil || result.Conflicts != 4 || result.Count != 5 ||
		len(result.Profiles) != 5 || result.Profiles[0].Conflict != "" || strings.Contains(out, "review_id") ||
		!strings.Contains(out, "unknown client") || !strings.Contains(out, "more than once") {
		t.Fatal("conflicts missing from review")
	}
	table, _ := run(t, selection, 0, "connections", "import-op", "-f", "-", "--dry-run", "--format", "table")
	if !strings.Contains(table, "4 conflicts") || strings.Contains(table, "--apply") {
		t.Fatal("table invited applying a blocked import")
	}
	run(t, selection, 2, "connections", "import-op", "-f", "-", "--apply", "--review-id", strings.Repeat("0", 64))
	if readProfileConfig(t) != before {
		t.Fatal("conflicting batch partially persisted")
	}
}

func TestOPBatchRequiresReview(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("PATH", t.TempDir())
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv("LAZYDB_AUDIT_DIR", dir)
	for _, args := range [][]string{
		{"-f", "--dry-run", "--apply"}, {"--invalid=do_not_emit", "--dry-run"}, {"-f", "-", "--dry-run=do_not_emit"},
	} {
		_, msg := run(t, opSelectionFixture, 2, append([]string{"connections", "import-op"}, args...)...)
		if strings.Contains(msg, "do_not_emit") {
			t.Fatal("unsafe parse failure")
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("invalid review wrote audit data")
	}
	id := strings.Repeat("0", 64)
	for _, args := range [][]string{
		{}, {"--apply"}, {"--review-id", id}, {"--apply", "--review-id", ""},
		{"--apply", "--review-id", id, "--review-id", id}, {"--dry-run", "--review-id", id},
		{"--apply", "--review-id", id, "--dry-run"}, {"--dry-run", "--demo=false"}, {"--dry-run", "--format", "csv"},
		{"--apply", "--review-id", id}, {"--apply", "--review-id", id, "--file", "-"},
	} {
		run(t, opSelectionFixture, 2, append([]string{"connections", "import-op", "-f", "-"}, args...)...)
	}
	run(t, "", 2, "connections", "import", "-f", "-", "--apply", "--review-id", id)
	run(t, "", 2, "--review-id", id)
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("unreviewed batch created profile directory")
	}
}
