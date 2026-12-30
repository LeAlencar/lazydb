//go:build !windows

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/secretref"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

func checkSecretGuide(t *testing.T, m *Model, title string) {
	t.Helper()
	if m.dialog == nil || m.dialog.mode != secretGuideDialog || m.dialog.title != title {
		t.Fatalf("expected %q guide", title)
	}
	checkCues(t, m, m.activePanel, "PROD", title, "^R reload", "esc")
	for _, width := range []int{32, 80, 144} {
		frame := checkFrame(t, m, width, 12)
		for _, s := range []string{"op://", "postgres://", "do_not_emit", "jump.invalid", "/private/", "private_table", "private draft", "driver diagnostic", "provider diagnostic", "/renamed", "/work"} {
			if strings.Contains(frame, s) {
				t.Fatal("sensitive provider, workspace or driver content in guide")
			}
		}
	}
}

func TestSecretGuideExplicitRetry(t *testing.T) {
	cfg, log, _ := secretFixture(t)
	cfg.Session.Enabled = false
	cfg.Connections[0].Name = "東京"
	cfg.Clients = []config.Client{{Name: "North", Profiles: []string{"東京"}, Aliases: config.ClientAliases{"prod": "東京"}}}
	m, drive := plainApp(t, cfg, "")
	programs := os.Getenv("PATH") // Only the synthetic executables installed by secretFixture.
	t.Setenv("PATH", t.TempDir())
	var calls int
	fresh := &recoveryDB{}
	m.open = func(_ context.Context, dsn string, readOnly bool, ssh *sshtunnel.Config) (db.Backend, error) {
		calls++
		if readOnly || ssh != cfg.Connections[0].SSH {
			t.Error("wrong SSH route or connection mode")
		}
		switch calls {
		case 1:
			if dsn != firstURL {
				t.Error("did not resolve the selected reference")
			}
			return nil, fmt.Errorf("driver diagnostic %s: %w", dsn, &pgconn.PgError{Code: "28P01", Message: dsn})
		case 2:
			return nil, errors.New("driver diagnostic: 28P01 access denied " + dsn)
		default:
			if dsn != nextURL {
				t.Error("reused old provider value")
			}
			return fresh, nil
		}
	}
	start := step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	drive(step(m, start()))
	checkSecretGuide(t, m, "Missing provider")
	if calls != 0 || m.pool != nil || m.secretID != "" {
		t.Fatal("missing CLI reached the driver")
	}
	if step(m, tea.KeyPressMsg{Code: tea.KeyEnter}) != nil || step(m, controlKey('y')) != nil {
		t.Fatal("guide started work without F12")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	typeText(m, ":")
	m.queryeditor.SetQuery("UPDATE private_table SET value = 3")
	step(m, controlKey('k'))
	typeText(m, "secret")
	if step(m, tea.KeyPressMsg{Code: tea.KeyEnter}) != nil {
		t.Fatal("guide invoked provider")
	}
	checkSecretGuide(t, m, "Missing provider")
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("guide read the provider")
	}
	t.Setenv("PATH", programs)
	t.Setenv("LAZYDB_FAKE_MODE", "locked")
	f12 := tea.KeyPressMsg{Code: tea.KeyF12}
	drive(step(m, f12))
	checkSecretGuide(t, m, "Reference unavailable")
	if calls != 0 || m.dsn != "" || m.secretID != "" {
		t.Fatal("locked provider left a target")
	}
	t.Setenv("LAZYDB_FAKE_MODE", "")
	drive(step(m, f12))
	checkSecretGuide(t, m, "Connection rejected")
	drive(step(m, f12))
	checkSecretGuide(t, m, "Inconclusive failure")
	if calls != 2 || m.secretID != "" || m.dsn != "" {
		t.Fatal("failed connection retained a resolved value")
	}
	cfg.ActiveConnIndex = 1
	m.addWorkspace("synthetic")
	other := m.workspace
	other.pool = &recoveryDB{}
	other.queryeditor.SetQuery("other private draft")
	m.activate(0)
	t.Setenv("LAZYDB_FAKE_VALUE", nextURL)
	retry := step(m, f12)
	if retry == nil || step(m, f12) != nil || calls != 2 {
		t.Fatal("missing or duplicate retry")
	}
	m.activate(1)
	drive(retry)
	if m.workspace != other || m.queryeditor.SQL() != "other private draft" || m.dialog != nil || m.pool == nil || len(m.tabs) != 2 {
		t.Fatal("retry changed another workspace")
	}
	m.activate(0)
	if m.pool != fresh || m.secretID != dsnID(nextURL) || m.dsn != "" || !m.production || m.clientName != "North" ||
		m.activePanel != panelQuery || m.queryeditor.SQL() != "UPDATE private_table SET value = 3" || len(fresh.calls) != 0 || calls != 3 {
		t.Fatal("retry lost the draft, replayed SQL or changed identity")
	}
	raw, err := os.ReadFile(log)
	if err != nil || strings.Count(string(raw), "read ") != 4 || strings.Contains(string(raw), "other") {
		t.Fatal("unexpected provider requests")
	}
	drive(step(m, tea.KeyPressMsg{Code: tea.KeyF5}))
	if m.dialog == nil || m.dialog.mode != runDialog || len(fresh.calls) != 0 {
		t.Fatal("retry bypassed production review")
	}
}

func TestSecretGuideReviewRenamedReference(t *testing.T) {
	cfg, log, _ := secretFixture(t)
	cfg.Session.Enabled = false
	cfg.Connections[0].Name = "/private/name"
	m, drive := plainApp(t, cfg, "")
	original := cfg.Connections[0]
	m.connmanager.SetActive(false)
	m.addWorkspaceFor("", original.SSH, &original)
	m.queryeditor.SetQuery("private draft")
	m.showSecretGuide()
	checkSecretGuide(t, m, "Reconnect profile")
	save := func(c config.Connection) {
		t.Helper()
		next := *cfg
		next.ActiveConnIndex = 0
		next.Connections = []config.Connection{cfg.Connections[1], c}
		if err := config.Save(&next); err != nil {
			t.Fatal(err)
		}
	}
	f12 := tea.KeyPressMsg{Code: tea.KeyF12}
	review := func(title string) {
		t.Helper()
		if step(m, controlKey('r')) != nil {
			t.Fatal("reload scheduled a connection")
		}
		checkSecretGuide(t, m, title)
		if cfg.Connections[0] != original || *m.secretProfile != original {
			t.Fatal("review mutated profile")
		}
	}
	save(original)
	review("Reference unchanged")
	renamed := original
	renamed.SecretRef = "op://work/renamed/url"
	save(renamed)
	review("Reference changed")
	save(original)
	if step(m, f12) != nil {
		t.Fatal("followed a second change after review")
	}
	checkSecretGuide(t, m, "Review expired")
	for _, alter := range []func(*config.Connection){
		func(c *config.Connection) { c.Production = false },
		func(c *config.Connection) { c.SSH = nil },
		func(c *config.Connection) { c.SecretRef = "vault://kv/path#url" },
		func(c *config.Connection) { c.Name = "elsewhere" },
	} {
		changed := renamed
		alter(&changed)
		save(changed)
		review("Cannot reload")
		if step(m, f12) != nil {
			t.Fatal("retried a blocked profile")
		}
	}
	masked := renamed
	if err := json.Unmarshal([]byte(`{"orders":["email"]}`), &masked.ReportMasks); err != nil {
		t.Fatal(err)
	}
	save(masked)
	review("Cannot reload")
	moved := *cfg
	moved.Connections = []config.Connection{renamed}
	moved.Clients = []config.Client{{Name: "Elsewhere", Profiles: []string{renamed.Name}}}
	if err := config.Save(&moved); err != nil {
		t.Fatal(err)
	}
	review("Cannot reload")
	save(renamed)
	review("Reference changed")
	step(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	if *m.secretProfile != original {
		t.Fatal("dismissing review changed the target")
	}
	m.showSecretGuide()
	review("Reference changed")
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("offline review read a secret")
	}
	t.Setenv("LAZYDB_FAKE_REF", string(renamed.SecretRef))
	pool := &recoveryDB{}
	m.open = func(_ context.Context, dsn string, _ bool, ssh *sshtunnel.Config) (db.Backend, error) {
		if dsn != firstURL || ssh != original.SSH {
			t.Error("review changed route or read the wrong field")
		}
		return pool, nil
	}
	drive(step(m, f12))
	calls, err := os.ReadFile(log)
	if err != nil || string(calls) != "read "+string(renamed.SecretRef)+"\n" || m.pool != pool || len(pool.calls) != 0 ||
		m.secretProfile.SecretRef != renamed.SecretRef || m.dsn != "" || m.queryeditor.SQL() != "private draft" || !m.production {
		t.Fatal("approved reference was not used exactly once")
	}
}

func TestSecretGuideMappedFieldsAndTimeout(t *testing.T) {
	cfg, log, _ := secretFixture(t)
	cfg.Session.Enabled = false
	c := &cfg.Connections[0]
	c.SecretRef = ""
	c.OPFields = secretref.OPFields{Item: "op://work/acme", Driver: "postgres"}.WithDefaults()
	t.Setenv("LAZYDB_FAKE_REF", c.OPFields.Item)
	t.Setenv("LAZYDB_FAKE_PASSWORD", "")
	m, drive := plainApp(t, cfg, "")
	m.open = func(context.Context, string, bool, *sshtunnel.Config) (db.Backend, error) {
		t.Error("incomplete lookup reached driver")
		return nil, errors.New("unexpected")
	}
	start := step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	drive(step(m, start()))
	checkSecretGuide(t, m, "Reference unavailable")
	before, err := os.ReadFile(log)
	if err != nil || !strings.Contains(string(before), "password") {
		t.Fatal("did not try mapped password field")
	}
	t.Setenv("LAZYDB_FAKE_MODE", "slow")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if dsn, err := c.ResolveDSNContext(ctx); dsn != "" || secretLookupProblem(err) != secretLookupTimeout {
		t.Fatal("lookup timeout was mistaken for a missing reference")
	}
	after, err := os.ReadFile(log)
	if err != nil || !strings.HasPrefix(string(after), string(before)) || strings.Count(string(after[len(before):]), "read ") != 1 {
		t.Fatal("timed out lookup continued reading")
	}
	if secretLookupProblem(errors.New("secret provider CLI not found on PATH")) != secretUnknown {
		t.Fatal("inferred a missing provider from error text")
	}
	for _, tc := range []struct {
		err  error
		want secretProblem
	}{
		{context.DeadlineExceeded, secretConnectTimeout},
		{os.ErrPermission, secretUnknown},
		{errors.New("password rejected"), secretUnknown},
		{context.Canceled, secretCancelled},
	} {
		if got := secretConnectionProblem(tc.err); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}
