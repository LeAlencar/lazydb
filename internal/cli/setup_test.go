package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/secretref"
)

func TestSetupDiscovery(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("LAZYDB_DSN", "postgres://do_not_emit@invalid")
	t.Setenv("OP_SERVICE_ACCOUNT_TOKEN", "do_not_emit")
	t.Setenv("BW_SESSION", "do_not_emit")
	t.Setenv("VAULT_TOKEN", "do_not_emit")
	audit := filepath.Join(t.TempDir(), "audit")
	t.Setenv("LAZYDB_AUDIT_DIR", audit)
	// Discovery must work even when the configuration cannot be read.
	path, err := config.Path()
	if err != nil || os.MkdirAll(path, 0700) != nil {
		t.Fatal("cannot install invalid config fixture")
	}
	doc := readCommandHelp(t, "setup")
	for _, args := range [][]string{{"setup"}, {"setup", "--json"}, {"--format=json", "setup"}, {"setup", "--format", "table"}} {
		in := strings.NewReader("do_not_emit\n")
		var out, stderr bytes.Buffer
		if code := Run(t.Context(), "test", args, in, &out, &stderr); code != 0 || stderr.Len() != 0 || int64(in.Len()) != in.Size() || strings.Contains(out.String(), "do_not_emit") {
			t.Fatalf("discovery read input or leaked private data with %v", args)
		}
		if slices.Contains(args, "table") {
			if !strings.Contains(out.String(), "Sign-in not checked") || !strings.Contains(out.String(), "missing") {
				t.Fatal(out.String())
			}
			continue
		}
		checkHelpSchema(t, doc.Forms[0].Result, out.String(), true)
		var status setupStatus
		if err := json.Unmarshal(out.Bytes(), &status); err != nil || status.SignIn != "not_checked" || len(status.Providers) != 3 {
			t.Fatal("missing provider status")
		}
		var ids []string
		for _, source := range status.Sources {
			ids = append(ids, source.ID)
		}
		if !slices.Equal(ids, []string{"demo", "sqlite", "env", "secret_ref", "keyring"}) {
			t.Fatal(ids)
		}
		for i, p := range status.Providers {
			if p.Available || p.Format != secretref.Formats()[i] {
				t.Fatalf("unexpected status: %v", p)
			}
		}
	}
	for _, args := range [][]string{
		{"setup", "do_not_emit"}, {"setup", "--dsn=do_not_emit"}, {"setup", "--yes"}, {"setup", "--demo"},
		{"--json=do_not_emit", "setup"}, {"setup", "--json", "--json"}, {"setup", "--limit=do_not_emit"},
		{"setup", "--production"}, {"setup", "--format=csv"}, {"setup", "--json", "--format=table"},
		{"setup", "--keyring"}, {"setup", "--secret-ref=do_not_emit"}, {"setup", "--conn=do_not_emit"},
	} {
		_, msg := run(t, "", 2, args...)
		if strings.Contains(msg, "do_not_emit") {
			t.Fatal("setup usage error leaked input")
		}
		if !slices.Contains(args, "--format=table") && !slices.Contains(args, "--format=csv") {
			checkHelpSchema(t, doc.ErrorSchema, msg, true)
		}
	}
	if _, err := os.Stat(audit); !os.IsNotExist(err) {
		t.Fatal("discovery or usage errors created an audit directory")
	}
}

func TestSetupUsesOnlyExecutablePresence(t *testing.T) {
	log := fakeOP(t)
	out, _ := run(t, "", 0, "setup", "--json")
	var status setupStatus
	if err := json.Unmarshal([]byte(out), &status); err != nil || status.SignIn != "not_checked" || strings.Contains(out, os.Getenv("PATH")) {
		t.Fatal("unsafe executable discovery")
	}
	for _, p := range status.Providers {
		if !p.Available {
			t.Fatalf("fake provider %s missing", p.Executable)
		}
	}
	m := setupFixture(t, "secret_ref")
	setupType(m, "team")
	setupType(m, testSecretRef)
	m.Update(setupSave)
	var receipt bytes.Buffer
	if err := m.finish(t.Context(), &receipt); err != nil || !strings.Contains(receipt.String(), "Saved") || strings.Contains(receipt.String(), testSecretRef) {
		t.Fatal("expected only public verification instructions after save")
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("setup executed a provider")
	}
}

var (
	setupEnter = tea.KeyPressMsg{Code: tea.KeyEnter}
	setupSave  = tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl}
)

func setupFixture(t *testing.T, id string) *setupWizard {
	t.Helper()
	m := newSetupWizard(setupStatus{setupSources, secretref.CheckProviders(), "not_checked"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	for i, source := range setupSources {
		if source.ID == id {
			if m.selected != i {
				t.Fatal("wrong source")
			}
			m.Update(setupEnter)
			return m
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	t.Fatal("unknown fixture source")
	return nil
}

func setupType(m *setupWizard, text string) {
	m.Update(tea.PasteMsg{Content: text})
	m.Update(setupEnter)
}

func TestSetupProfileReviewAndSave(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("DB_URL", "postgres://do_not_emit@invalid")
	file := filepath.Join(t.TempDir(), "existing file.db")
	if err := os.WriteFile(file, []byte("not a database"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Connections: []config.Connection{{Name: "existing", Host: "private.invalid", Port: 5432, Username: "unused", Password: "do_not_emit", Database: "shop"}},
		Clients:     []config.Client{{Name: "North", Profiles: []string{"existing"}, Aliases: config.ClientAliases{"prod": "existing"}}},
		History:     true,
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		source, value, next string
		want                config.Connection
	}{
		{"env", "DB_URL", "Set DB_URL privately", config.Connection{Name: "New name", Env: "DB_URL", Production: true}},
		{"secret_ref", testSecretRef, "op is on PATH", config.Connection{Name: "live", SecretRef: testSecretRef}},
		{"sqlite", file, "Test the connection", config.Connection{Name: "local", Driver: "sqlite", Database: file}},
	} {
		before := readProfileConfig(t)
		m := setupFixture(t, tc.source)
		setupType(m, tc.want.Name)
		setupType(m, tc.value)
		if tc.want.Production {
			m.Update(tea.KeyPressMsg{Code: 'p', Text: "p"})
		}
		m.Update(setupEnter)
		view := ansi.Strip(m.View().Content)
		if m.step != reviewProfile || m.confirmed || m.preview != tc.want || !strings.Contains(view, "Production") || !strings.Contains(view, "Ctrl+Y save") || strings.Contains(view, "do_not_emit") || before != readProfileConfig(t) {
			t.Fatalf("%s failed to preview settings safely", tc.source)
		}
		m.Update(setupSave)
		var out bytes.Buffer
		if err := m.finish(t.Context(), &out); err != nil || !m.confirmed || strings.Contains(out.String(), "do_not_emit") || !strings.Contains(out.String(), tc.next) || !strings.Contains(out.String(), "ping --json") {
			t.Fatalf("%s missing safe verification steps: %v", tc.source, err)
		}
		cfg.Connections = append(cfg.Connections, tc.want)
		if got, err := config.Load(); err != nil || !reflect.DeepEqual(cfg, got) {
			t.Fatalf("%s changed existing settings or saved the wrong connection", tc.source)
		}
	}
}

func TestSetupDeclinesUnsafeInput(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("PATH", t.TempDir())
	cfg := &config.Config{Connections: []config.Connection{{Name: "old", Env: "OLD_URL"}}, Clients: []config.Client{{Name: "work", Profiles: []string{"old"}, Aliases: config.ClientAliases{"dev": "old"}}}}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	before := readProfileConfig(t)
	for _, tc := range []struct{ source, name, value string }{
		{"env", "old", "NEW_URL"}, {"env", "work/dev", "OTHER_URL"}, {"env", "new", "postgres://do_not_emit@invalid"},
		{"env", "new", ""}, {"secret_ref", "new", "op://do_not_emit"}, {"sqlite", "new", "missing-do_not_emit"},
	} {
		m := setupFixture(t, tc.source)
		setupType(m, tc.name)
		if m.step == enterSource {
			setupType(m, tc.value)
		}
		if m.step == reviewProfile || m.message == "" || strings.Contains(m.message, "do_not_emit") {
			t.Fatal("invalid profile passed validation or leaked input in a diagnostic")
		}
		m.Update(setupSave)
		if m.confirmed || readProfileConfig(t) != before {
			t.Fatal("validation changed configuration")
		}
	}
	m := setupFixture(t, "env")
	setupType(m, "fresh")
	setupType(m, "DB_URL")
	m.Update(setupSave)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	if err := m.finish(ctx, &out); err == nil || readProfileConfig(t) != before {
		t.Fatal("cancelled save changed configuration")
	}
	// A name that was free during review might now belong to another profile.
	cfg.AddConnection(config.Connection{Name: "fresh", Env: "OTHER_URL"})
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	before = readProfileConfig(t)
	if err := m.finish(t.Context(), &out); err == nil || readProfileConfig(t) != before {
		t.Fatal("save overwrote a newly added profile")
	}
}

func TestSetupInstructionsAndCancellation(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("PATH", t.TempDir())
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	for id, command := range map[string]string{"demo": "lazydb --demo", "keyring": "lazydb connections add work --keyring"} {
		m := setupFixture(t, id)
		var out bytes.Buffer
		if err := m.finish(t.Context(), &out); err != nil || !strings.Contains(out.String(), command) || !strings.Contains(out.String(), "ping --json") {
			t.Fatalf("missing %s instructions", id)
		}
	}
	for _, step := range []setupStep{chooseSource, enterName, enterSource, reviewProfile} {
		m := setupFixture(t, "env")
		if step == chooseSource {
			m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
		}
		if step >= enterSource {
			setupType(m, "new")
		}
		if step == reviewProfile {
			setupType(m, "DB_URL")
		}
		if m.step != step {
			t.Fatal("unexpected step", m.step)
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
		m.Update(setupSave) // queued keys cannot revive a cancelled wizard
		var out bytes.Buffer
		if err := m.finish(t.Context(), &out); err != nil || !strings.Contains(out.String(), "Nothing saved") {
			t.Fatalf("unexpected cancellation result at step %d", step)
		}
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("instructions or cancellation created configuration")
	}
}

func TestSetupReviewVisibility(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("PATH", t.TempDir())
	m := setupFixture(t, "secret_ref")
	m.Update(tea.WindowSizeMsg{Width: 48, Height: 14})
	checkScreen := func() {
		t.Helper()
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) > m.height {
			t.Fatalf("too many rows in step %d: %q", m.step, lines)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > m.width {
				t.Fatalf("wide line in step %d: %q", m.step, line)
			}
		}
	}
	checkScreen()
	setupType(m, "Relatórios")
	checkScreen()
	m.Update(tea.PasteMsg{Content: "postgres://do_not_emit@invalid"})
	if strings.Contains(m.View().Content, "do_not_emit") || m.value.Value() != "" {
		t.Fatal("displayed a database URL")
	}
	setupType(m, "op://work/"+strings.Repeat("a", 320)+"/url")
	checkScreen()
	m.Update(setupSave)
	if m.step != reviewProfile || m.confirmed || !strings.Contains(m.View().Content, "Enlarge") {
		t.Fatal("allowed saving a clipped preview")
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	checkScreen()
	m.Update(setupSave)
	if !m.confirmed {
		t.Fatal("full preview was unavailable after resizing")
	}
}
