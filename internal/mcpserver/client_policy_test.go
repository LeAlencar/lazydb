package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/privatefile"
)

func restrictFixture(t *testing.T, base, recipe string) ClientRestriction {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "reviewed")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return ClientRestriction{Client: "North", DiscoveryPath: writePolicy(t, base), RecipePath: writePolicy(t, recipe), OutputDir: dir, Timeout: 15 * time.Second}
}

func applyRestriction(t *testing.T, req ClientRestriction) (ClientPolicyReview, string) {
	t.Helper()
	review, err := RestrictClientPolicy(t.Context(), req)
	if err != nil || review.Applied || len(review.ReviewID) != 64 {
		t.Fatal("no preview", err)
	}
	assertEmpty(t, req.OutputDir)
	req.ReviewID = review.ReviewID
	saved, err := RestrictClientPolicy(t.Context(), req)
	if err != nil || !saved.Applied || saved.ReviewID != req.ReviewID {
		t.Fatal("cannot save reviewed policy", err)
	}
	path := filepath.Join(req.OutputDir, "discovery.toml")
	data, err := privatefile.Read(path, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LoadDiscovery(path); err != nil {
		t.Fatal(err)
	}
	again, err := RestrictClientPolicy(t.Context(), req)
	after, readErr := os.ReadFile(path)
	if err != nil || readErr != nil || again.ReviewID != review.ReviewID || !bytes.Equal(after, data) {
		t.Fatal("repeat save changed the grant", err, readErr)
	}
	return review, string(data)
}

const restrictCatalog = `version=1
mode="catalog"
tools=["tables","describe","join"]
catalog=[{schema="main",table="orders"},{schema="main",table="another"}]`

func TestClientRestrictionDiscovery(t *testing.T) {
	isolatedDiscovery(t)
	cfg := discoveryDatabases(t)
	cfg.Clients = []config.Client{{Name: "North", Profiles: []string{"private_value_A", "private_value_B", "private_value_ungranted"}}}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	req := restrictFixture(t, discoveryGrants, restrictCatalog)
	review, body := applyRestriction(t, req)
	if len(review.Connections) != 2 || strings.Contains(body, "private_value_ungranted") || strings.Contains(body, ".sqlite") {
		t.Fatal("client membership added an unapproved profile or target")
	}
	a, b := review.Connections[0], review.Connections[1]
	if a.Mode != "catalog" || !slices.Equal(a.Tools, []string{"describe", "tables"}) || a.Limits.MaxLimit != 1 ||
		!slices.Equal(a.Catalog, []catalog.Name{{Schema: "main", Table: "orders"}}) ||
		b.Mode != "catalog" || !slices.Equal(b.Tools, []string{"tables"}) || b.Limits.MaxLimit != 2 || b.Limits.MaxResultBytes != 512 || len(b.Catalog) != 2 {
		t.Fatal("incorrect intersection", review)
	}
	s, _ := discoverySession(t, t.Context(), body)
	assertTools(t, s, "describe", "list_connections", "tables")
	for _, name := range []string{"sales", "catalog"} {
		got := call(t, s, "tables", args{"connection": name}, false)
		if !strings.Contains(got, "orders") || strings.Contains(got, "hidden") {
			t.Fatal("catalog scope lost", got)
		}
	}
	checkToolError(t, s, "describe", args{"connection": "sales", "schema": "main", "table": "orders"}, "permission_denied", "check_permissions")
	for _, name := range []string{"catalog", "sales"} {
		checkToolError(t, s, "query", args{"connection": name, "sql": "SELECT 'private_value'"}, "permission_denied", "check_permissions")
	}

	// A database-role recipe cannot lift a base catalog restriction.
	broader := restrictFixture(t, body, `version=1
mode="database-role"
tools=["query","tables","describe","join","ping"]`)
	next, second := applyRestriction(t, broader)
	if !slices.Equal(next.Connections[0].Catalog, a.Catalog) || second != body {
		t.Fatal("recompilation widened the catalog or tools")
	}
}

func TestClientRestrictionReports(t *testing.T) {
	src, dir := reportFixtures(t, "SELECT 'private_a' AS secret, 'private_b' AS email, 'private_c' AS phone")
	if err := os.WriteFile(filepath.Join(src, "other.sql"), []byte("SELECT 1 AS id"), 0600); err != nil {
		t.Fatal(err)
	}
	var cfg config.Config
	if err := json.Unmarshal([]byte(`{"clients":[{"name":"North","profiles":["reader"]}],"connections":[{"name":"reader","env":"RESTRICT_TEST","required_report_masks":{"Orders":["phone"]}}]}`), &cfg); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(&cfg); err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf(`[[connections]]
name="exports"
profile="reader"
mode="database-role"
tools=["query","run_report","list_reports"]
reports=["orders","other"]
expires_at="2099-01-01T00:00:00Z"
[connections.limits]
timeout_ms=4000
max_rows=5
max_bytes=65536
[connections.output]
directory=%q
formats=["csv"]
max_rows=10
max_bytes=100000
masks=[{report="orders",columns=["secret"]},{report="other",columns=["id"]}]`, dir)
	recipe := `version=1
mode="reports-only"
tools=["list_reports","run_report","describe_report"]
reports=["orders","unapproved"]
masks=[{report="orders",columns=["email","secret"]},{report="unapproved",columns=["phone"]}]`
	// Reject a disjoint report scope even though list_reports is common.
	conflict := restrictFixture(t, base, "version=1\nmode='reports-only'\ntools=['list_reports']\nreports=['missing']")
	if plan, err := RestrictClientPolicy(t.Context(), conflict); err == nil || plan.ReviewID != "" {
		t.Fatal("approved a report with no matching grant")
	}
	req := restrictFixture(t, base, recipe)
	preview, err := RestrictClientPolicy(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	changed := req
	changed.ReviewID = preview.ReviewID
	template := filepath.Join(src, "orders.sql")
	original, err := os.ReadFile(template)
	if err != nil || os.WriteFile(template, []byte("SELECT 'do_not_emit' AS secret"), 0600) != nil {
		t.Fatal("cannot prepare changed template")
	}
	if plan, err := RestrictClientPolicy(t.Context(), changed); err == nil || plan.ReviewID != "" || strings.Contains(err.Error(), "do_not_emit") {
		t.Fatal("accepted changed report or exposed template")
	}
	if err := os.WriteFile(template, original, 0600); err != nil {
		t.Fatal(err)
	}
	review, body := applyRestriction(t, req)
	row := review.Connections[0]
	if !slices.Equal(row.Tools, []string{"list_reports", "run_report"}) || row.Mode != "reports-only" ||
		!slices.Equal(row.Reports, []string{"orders"}) || row.MaskCounts["orders"] != 3 || row.ExpiresAt != "2099-01-01T00:00:00Z" ||
		row.Output == nil || row.Output.MaxRows != 5 || row.Output.MaxBytes != 65536 || row.Limits.TimeoutMS != 4000 ||
		strings.Contains(body, "unapproved") || strings.Contains(body, "other") || strings.Contains(body, "private_a") {
		t.Fatal("report scope changed", review)
	}
	assertEmpty(t, dir)
	// Profile masks reviewed at compile time must survive later removal.
	cfg.Connections[0].ReportMasks = config.Connection{}.ReportMasks
	if err := config.Save(&cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RESTRICT_TEST", "demo:")
	s, _ := discoverySession(t, t.Context(), body)
	assertTools(t, s, "list_connections", "list_reports", "run_report")
	got := call(t, s, "run_report", args{"connection": "exports", "name": "orders"}, false)
	var receipt export.Summary
	if json.Unmarshal([]byte(got), &receipt) != nil || len(receipt.Files) != 1 {
		t.Fatal("invalid receipt", got)
	}
	data, err := os.ReadFile(filepath.Join(dir, receipt.Files[0]))
	if err != nil || bytes.Contains(data, []byte("private_")) || bytes.Count(data, []byte("[REDACTED]")) != 3 {
		t.Fatal("mask union was not enforced", err)
	}
	list := restrictFixture(t, body, `version=1
mode="reports-only"
tools=["list_reports"]
reports=["orders"]`)
	_, only := applyRestriction(t, list)
	if strings.Contains(only, "output") || strings.Contains(only, "run_report") {
		t.Fatal("removed export tool retained output")
	}
}

func TestClientRestrictionInvalidScopes(t *testing.T) {
	isolatedDiscovery(t)
	cfg := &config.Config{Connections: []config.Connection{{Name: "reader", Env: "UNSET_RESTRICT"}}, Clients: []config.Client{{Name: "North", Profiles: []string{"reader"}, Aliases: config.ClientAliases{"qa": "reader"}}}}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	const base = `[[connections]]
name="qa"
profile="reader"
mode="catalog"
tools=["tables"]
catalog=[{schema="main",table="orders"}]`
	const raw = "version=1\nmode='database-role'\ntools=['query']"
	const reports = "version=1\nmode='reports-only'\ntools=['run_report']\nreports=['orders']"
	const rawBase = "[[connections]]\nname='qa'\nprofile='reader'\nmode='database-role'\ntools=['query']"
	var cases [][2]string
	for _, extra := range []string{"columns=['private_value']", "catalog=[{schema='main',table='orders',columns=['id']}]", "allow_columns=['id']", "catalog=[]"} {
		cases = append(cases, [2]string{rawBase, raw + "\n" + extra}, [2]string{rawBase + "\n" + extra, raw})
	}
	for _, recipe := range []string{
		"", "version=1\ntools=['query']", "version=1\nmode='catalog'\ntools=['tables']", raw, raw + "\ncolumns=['private_value']",
		raw + "\ncatalog=[]", raw + "\nallow_columns=['x']", reports, reports + "\nmasks=[{report='orders',columns=[]}]",
		reports + "\nmasks=[{report='other',columns=['email']}]", restrictCatalog + "\nprofile='reader'",
		strings.Replace(restrictCatalog, "orders", "Orders", 1), strings.Replace(restrictCatalog, "tables", "query", 1),
		strings.Replace(restrictCatalog, "join", "private_value", 1), strings.Replace(restrictCatalog, "join", "tables", 1),
		strings.Replace(restrictCatalog, `table="orders"`, `table="orders",columns=["private_value"]`, 1),
	} {
		cases = append(cases, [2]string{base, recipe})
	}
	for _, approved := range []string{
		"", strings.Replace(base, "reader", "North/qa", 1), strings.Replace(base, "reader", "missing", 1),
		strings.Split(base, "catalog=")[0], base + "\nexpires_at='2000-01-01T00:00:00Z'",
		strings.Replace(base, "tables", "query", 1), strings.Replace(base, `table="orders"`, `table="orders",columns=["private_value"]`, 1),
	} {
		cases = append(cases, [2]string{approved, restrictCatalog})
	}
	for i, tc := range cases {
		req := restrictFixture(t, tc[0], tc[1])
		if plan, err := RestrictClientPolicy(t.Context(), req); err == nil || plan.ReviewID != "" || strings.Contains(err.Error(), "private_value") {
			t.Errorf("accepted or exposed case %d", i)
		}
		assertEmpty(t, req.OutputDir)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req := restrictFixture(t, base, restrictCatalog)
	if _, err := RestrictClientPolicy(ctx, req); err != context.Canceled {
		t.Fatal("ignored canceled request")
	}
}
