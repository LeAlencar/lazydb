//go:build unix

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Run the command in a child because it clears its entire environment.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "opsmoke-child" {
		os.Args = os.Args[1:]
		main()
		return
	}
	os.Exit(m.Run())
}

func TestOPSmoke(t *testing.T) {
	const (
		consent = "--live-disposable-vault"
		vault   = "vvvvvvvvvvvvvvvvvvvvvvvvvv"
		item    = "iiiiiiiiiiiiiiiiiiiiiiiiii"
		token   = "synthetic-test-token"
		guard   = "supply the disposable vault ID, item ID and dedicated test token"
		scope   = "cannot confirm the single disposable fixture"
		resolve = "synthetic profile resolution failed"
		refused = "expected a redacted refusal for the unavailable item"
	)
	fake, err := os.ReadFile("testdata/op")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, mode, calls, failure string
		args, env                  []string
	}{
		{name: "disabled", args: []string{}, failure: "disabled: see docs/1password-smoke.md for operator consent"},
		{name: "extra argument", args: []string{consent, "do_not_emit"}, failure: "disabled: see docs/1password-smoke.md for operator consent"},
		{name: "CI", env: []string{"CI=true"}, failure: "disabled in CI"},
		{name: "Actions", env: []string{"GITHUB_ACTIONS="}, failure: "disabled in CI"},
		{name: "missing vault", env: []string{"LAZYDB_TEST_OP_VAULT_ID="}, failure: guard},
		{name: "vault name", env: []string{"LAZYDB_TEST_OP_VAULT_ID=Personal"}, failure: guard},
		{name: "missing item", env: []string{"LAZYDB_TEST_OP_ITEM_ID="}, failure: guard},
		{name: "item path", env: []string{"LAZYDB_TEST_OP_ITEM_ID=do_not_emit/field"}, failure: guard},
		{name: "no dedicated token", env: []string{"LAZYDB_TEST_OP_TOKEN="}, failure: guard},
		{name: "missing CLI", mode: "no-op", failure: "expected op on a trusted absolute PATH"},
		{name: "relative temp directory", env: []string{"TMPDIR=."}, failure: "expected an absolute temporary directory"},
		{name: "locked", mode: "locked", calls: "L", failure: scope},
		{name: "empty vault", mode: "empty", calls: "L", failure: scope},
		{name: "wrong vault", mode: "vault", calls: "L", failure: scope},
		{name: "extra item", mode: "extra", calls: "L", failure: scope},
		{name: "wrong item", mode: "other", calls: "L", failure: scope},
		{name: "missing title marker", mode: "unmarked", calls: "L", failure: scope},
		{name: "denied fixture", mode: "denied", calls: "LR", failure: resolve},
		{name: "wrong URL", mode: "wrong", calls: "LR", failure: resolve},
		{name: "unexpected success", mode: "found", calls: "LRM", failure: refused},
		{name: "invalid URL is not refusal", mode: "invalid", calls: "LRM", failure: refused},
		{name: "lost access", mode: "lost", calls: "LRMR", failure: resolve},
		{name: "success", calls: "LRMR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.mode != "no-op" {
				if err := os.WriteFile(filepath.Join(dir, "op"), fake, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "mode"), []byte(tc.mode+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			scratch := t.TempDir()
			args := tc.args
			if args == nil {
				args = []string{consent}
			}
			cmd := exec.CommandContext(t.Context(), os.Args[0], append([]string{"opsmoke-child"}, args...)...)
			cmd.Env = append([]string{
				"PATH=" + dir, "TMPDIR=" + scratch, "HOME=" + dir, "XDG_CONFIG_HOME=" + dir,
				"GORACE=atexit_sleep_ms=0", "LAZYDB_TEST_OP_VAULT_ID=" + vault,
				"LAZYDB_TEST_OP_ITEM_ID=" + item, "LAZYDB_TEST_OP_TOKEN=" + token,
				"OP_SERVICE_ACCOUNT_TOKEN=ambient", "OP_SESSION_other=ambient", "OP_CONNECT_HOST=ambient",
				"OP_CONFIG_DIR=" + dir, "LAZYDB_DSN=ambient", "LAZYDB_AUDIT_DIR=" + dir,
			}, tc.env...)
			var out, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &stderr
			err := cmd.Run()
			if tc.failure == "" {
				if err != nil || stderr.Len() != 0 || out.String() != "PASS: synthetic profile resolved, unavailable item refused, diagnostics redacted\n" {
					t.Fatal("unexpected success receipt or leaked output")
				}
			} else if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || out.Len() != 0 || stderr.String() != tc.failure+"\n" {
				t.Fatal("unexpected failure status or unredacted diagnostics")
			}
			calls, err := os.ReadFile(filepath.Join(dir, "calls"))
			if (err != nil && !os.IsNotExist(err)) || string(calls) != tc.calls {
				t.Fatal("unexpected provider calls")
			}
			if files, err := os.ReadDir(scratch); err != nil || len(files) != 0 {
				t.Fatal("temporary state left behind")
			}
		})
	}
}
