//go:build unix

// Command opsmoke checks a disposable 1Password fixture. See docs/1password-smoke.md.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/opmeta"
	"github.com/lealencar/lazydb/internal/secretref"
)

const (
	fixtureURL = "postgres://smoke:synthetic@lazydb.invalid/fixture"
	// Require the exact redacted provider failure. A malformed URL, timeout
	// or error containing extra diagnostic text must fail the smoke test.
	refusal = "cannot read secret, check provider authentication, permissions and the referenced field"
)

var fixtureID = regexp.MustCompile(`^[a-z0-9]{26}$`)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("PASS: synthetic profile resolved, unavailable item refused, diagnostics redacted")
}

func run(ctx context.Context, args []string) (result error) {
	if len(args) != 1 || args[0] != "--live-disposable-vault" {
		return errors.New("disabled: see docs/1password-smoke.md for operator consent")
	}
	_, ci := os.LookupEnv("CI")
	_, actions := os.LookupEnv("GITHUB_ACTIONS")
	if ci || actions {
		return errors.New("disabled in CI")
	}
	vault := os.Getenv("LAZYDB_TEST_OP_VAULT_ID")
	item := os.Getenv("LAZYDB_TEST_OP_ITEM_ID")
	token := os.Getenv("LAZYDB_TEST_OP_TOKEN")
	if !fixtureID.MatchString(vault) || !fixtureID.MatchString(item) || strings.TrimSpace(token) == "" {
		return errors.New("supply the disposable vault ID, item ID and dedicated test token")
	}
	op, err := exec.LookPath("op")
	if err != nil || !filepath.IsAbs(op) {
		return errors.New("expected op on a trusted absolute PATH")
	}
	if !filepath.IsAbs(os.TempDir()) {
		return errors.New("expected an absolute temporary directory")
	}
	dir, err := os.MkdirTemp("", "lazydb-opsmoke-*")
	if err != nil {
		return errors.New("cannot create temporary directory")
	}
	defer func() {
		if os.RemoveAll(dir) != nil {
			result = errors.New("temporary directory cleanup failed")
		}
	}()

	// This standalone process must never fall back to a desktop session,
	// Connect server, personal CLI config or ambient service account.
	os.Clearenv()
	for key, value := range map[string]string{
		"PATH": filepath.Dir(op), "HOME": dir, "TMPDIR": dir,
		"XDG_CONFIG_HOME": dir, "XDG_CACHE_HOME": dir, "OP_CONFIG_DIR": dir,
		"OP_SERVICE_ACCOUNT_TOKEN": token,
	} {
		if os.Setenv(key, value) != nil {
			return errors.New("cannot isolate the test environment")
		}
	}

	return smoke(ctx, dir, vault, item)
}

func smoke(ctx context.Context, dir, vault, item string) error {
	items, err := opmeta.List(ctx, vault, "")
	if err != nil || len(items) != 1 || items[0].ID != item || !strings.HasPrefix(items[0].Label, "lazydb-smoke-") {
		return errors.New("cannot confirm the single disposable fixture")
	}

	ref := func(target string) secretref.Reference {
		return secretref.Reference("op://" + vault + "/" + target + "/database_url")
	}
	path := filepath.Join(dir, "lazydb", "config.json")
	cfg := &config.Config{ActiveConnIndex: -1, Connections: []config.Connection{
		{Name: "fixture", SecretRef: ref(item)},
		{Name: "missing", SecretRef: ref("lazydb-unavailable")},
	}}
	if config.SaveToPath(path, cfg) != nil {
		return errors.New("cannot save temporary profiles")
	}
	cfg, err = config.LoadFromPath(path)
	if err != nil {
		return errors.New("cannot reload temporary profiles")
	}
	// Bracket the refusal with successful reads so a lost session cannot
	// turn a persistent outage into a pass. Never open a database.
	for _, name := range []string{"fixture", "missing", "fixture"} {
		index, err := cfg.ResolveConnection(name)
		if err != nil {
			return errors.New("cannot select temporary profile")
		}
		dsn, err := cfg.Connections[index].ResolveDSNContext(ctx)
		if name == "missing" {
			if dsn != "" || err == nil || err.Error() != refusal {
				return errors.New("expected a redacted refusal for the unavailable item")
			}
		} else if err != nil || dsn != fixtureURL {
			return errors.New("synthetic profile resolution failed")
		}
	}
	return nil
}
