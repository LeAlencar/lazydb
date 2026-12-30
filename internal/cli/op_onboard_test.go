package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
)

const opOnboarding = `{"version":2,"vault":"v2","client":{"name":"North","create":true},"profiles":[
	{"name":"north-test","alias":"qa","item":"i1","fields":{"driver":"postgres","host_field":"h2","password_field":"p1"}},
	{"name":"north-live","alias":"prod","item":"i2","url_field":"f2","production":true,"required_report_masks":{"Sales-2":["private_email","phone"]}}
]}`

func TestOPOnboardingFakeMetadata(t *testing.T) {
	log := fakeOPList(t)
	items, _ := run(t, "", 0, "connections", "op-list", "v2", "databases", "--json")
	fields, _ := run(t, "", 0, "connections", "op-list", "v2", "fields", "i1", "i2", "--json")
	if strings.Count(items, "Warehouse") != 2 || strings.Count(fields, "Server") != 2 ||
		!strings.Contains(fields, `"item":"i1","field":"h2"`) || !strings.Contains(fields, `"item":"i2","field":"f2"`) {
		t.Fatal("missing distinct choices for repeated labels")
	}
	calls, err := os.ReadFile(log)
	if err != nil || bytes.Contains(calls, []byte("read")) {
		t.Fatal("unexpected fake provider calls")
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	cmd := []string{"connections", "import-op", "-f", "-"}
	out, _ := run(t, opOnboarding, 0, append(cmd, "--dry-run", "--json")...)
	table, _ := run(t, opOnboarding, 0, append(cmd, "--dry-run", "--format", "table")...)
	form := readCommandHelp(t, "connections import-op").Forms[0]
	checkHelpSchema(t, form.Result, out, true)
	var plan opImportResult
	if json.Unmarshal([]byte(out), &plan) != nil || !plan.DryRun || plan.ClientAction != "create" || len(plan.ReviewID) != 64 ||
		len(plan.Profiles) != 2 || plan.Profiles[0].Alias != "qa" || plan.Profiles[1].MaskCounts["Sales-2"] != 2 ||
		!plan.Profiles[1].Production || !strings.Contains(table, "prod") || !strings.Contains(table, "Sales-2") {
		t.Fatal("incomplete onboarding review", out, table)
	}
	apply := append(cmd, "--apply", "--review-id", plan.ReviewID, "--json")
	for _, change := range [][2]string{{"prod\"", "live\""}, {"h2", "h1"}, {"private_email", "other"}, {"North", "South"}} {
		run(t, strings.Replace(opOnboarding, change[0], change[1], 1), 2, apply...)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stdout, stderr bytes.Buffer
	if Run(ctx, "test", apply, strings.NewReader(opOnboarding), &stdout, &stderr) != 1 || stdout.Len() != 0 {
		t.Fatal("ignored canceled apply")
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("review or canceled apply created a configuration")
	}
	receipt, _ := run(t, opOnboarding, 0, apply...)
	if receipt != strings.Replace(out, `"dry_run":true`, `"dry_run":false`, 1) {
		t.Fatal("receipt differs from reviewed plan")
	}
	for _, token := range []string{"op://", "do_not_emit", "password_field", "private_email", "v2", "h2", "f2"} {
		if strings.Contains(strings.ReplaceAll(out+table+receipt, plan.ReviewID, ""), token) {
			t.Fatal("private metadata leaked")
		}
	}
	cfg, err := config.Load()
	if err != nil || cfg.ActiveConnIndex != -1 || len(cfg.Connections) != 2 || len(cfg.Clients) != 1 {
		t.Fatal("wrong client configuration", err)
	}
	qa, errQA := cfg.ResolveConnection("North/qa")
	live, errLive := cfg.ResolveConnection("North/prod")
	if errQA != nil || errLive != nil || qa != 0 || live != 1 || cfg.Connections[qa].Production ||
		cfg.Connections[qa].OPFields.Item != "op://v2/i1" || cfg.Connections[qa].OPFields.HostField != "h2" ||
		cfg.Connections[qa].OPFields.PasswordField != "p1" || cfg.Connections[live].SecretRef != "op://v2/i2/f2" ||
		!cfg.Connections[live].Production || !slices.Equal(cfg.Connections[live].RequiredReportMasks("sales-2"), []string{"private_email", "phone"}) {
		t.Fatal("environment guard, reference or mask lost")
	}
	before := readProfileConfig(t)
	run(t, opOnboarding, 2, apply...)
	repeat := strings.NewReplacer("North", "South", "north-", "south-").Replace(opOnboarding)
	out, _ = run(t, repeat, 0, append(cmd, "--dry-run", "--json")...)
	if strings.Count(out, "item already imported") != 2 || strings.Contains(out, "review_id") || before != readProfileConfig(t) {
		t.Fatal("allowed reimport under new names", out)
	}
	if after, err := os.ReadFile(log); err != nil || !bytes.Equal(after, calls) {
		t.Fatal("review or apply called a provider")
	}
}

func TestOPOnboardingExtendStale(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("PATH", t.TempDir())
	cfg := &config.Config{
		Connections:     []config.Connection{{Name: "other", Env: "OTHER_URL"}, {Name: "owned", Env: "OWNED_URL"}},
		Clients:         []config.Client{{Name: "North", Profiles: []string{"owned"}, Aliases: config.ClientAliases{"old": "owned"}}, {Name: "South", Profiles: []string{"other"}}},
		ActiveConnIndex: 1,
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	raw := strings.Replace(opOnboarding, `"create":true`, `"create":false`, 1)
	dry := []string{"connections", "import-op", "-f", "-", "--dry-run", "--json"}
	preview := func() []string {
		t.Helper()
		out, _ := run(t, raw, 0, dry...)
		var plan opImportResult
		if json.Unmarshal([]byte(out), &plan) != nil || plan.ClientAction != "extend" || plan.ReviewID == "" {
			t.Fatal("missing extension plan")
		}
		return []string{"connections", "import-op", "-f", "-", "--apply", "--review-id", plan.ReviewID}
	}
	before := readProfileConfig(t)
	for _, change := range [][2]string{{"north-live", "other"}, {`"prod"`, `"qa"`}, {`"prod"`, `"old"`}, {"north-live", "north-test"}, {"i2", "I1"}} {
		out, _ := run(t, strings.Replace(raw, change[0], change[1], 1), 0, dry...)
		if !strings.Contains(out, `"conflicts":1`) || strings.Contains(out, "review_id") || before != readProfileConfig(t) {
			t.Fatal("unsafe conflicting plan", out)
		}
	}
	apply := preview()
	cfg.Clients[0].Aliases = config.ClientAliases{"new": "owned"}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	before = readProfileConfig(t)
	run(t, raw, 2, apply...)
	if readProfileConfig(t) != before {
		t.Fatal("stale import overwrote config")
	}
	run(t, raw, 0, preview()...)
	saved, err := config.Load()
	if err != nil || len(saved.Clients) != 2 || len(saved.Connections) != 4 || saved.ActiveConnIndex != 1 ||
		saved.Clients[0].Aliases["new"] != "owned" || saved.Clients[0].Aliases["prod"] != "north-live" ||
		saved.ClientForProfile("other") != "South" {
		t.Fatal("extension replaced existing settings")
	}
}
