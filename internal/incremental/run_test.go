package incremental

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

func windowFixture(t *testing.T) (Request, string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "USERPROFILE", "APPDATA"} {
		t.Setenv(name, dir)
	}
	t.Setenv("WINDOW_DEMO", db.DemoDSN)
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	r := testRequest(t, dir, "101", "104")
	scope := digest(r.Profile.Name, r.Window.Name, r.Window.ParameterDigest)
	return r, filepath.Join(filepath.Dir(path), "report-checkpoints", scope+".json")
}

func testRequest(t *testing.T, dir, lower, upper string) Request {
	t.Helper()
	tmpl, err := reporttemplate.Parse("private_template", "SELECT id FROM orders WHERE id >= {{lower:int}} AND id < {{upper:int}} AND status <> {{private_param:text}} ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	w, err := tmpl.Window([]string{"private_param=private_value"}, upper)
	if err != nil {
		t.Fatal(err)
	}
	return Request{
		Profile: config.Connection{Name: "private_profile", Env: "WINDOW_DEMO"},
		Window:  w, Lower: lower, CSV: filepath.Join(dir, "private-"+upper+".csv"),
	}
}

// Kill a process at the publication/commit boundary. The real OS lock must
// be released and an unfinished state write must not replace the old cursor.
func TestWindowCrash(t *testing.T) {
	if dir := os.Getenv("LAZYDB_WINDOW_CRASH_CHILD"); dir != "" {
		r := testRequest(t, dir, "", "106")
		_, _, err := r.run(t.Context(), false, func(_ checkpoint, _ context.Context, root *os.Root, _ string) error {
			if err := root.WriteFile(".checkpoint-interrupted", []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
			os.Exit(71)
			return nil
		})
		t.Fatal("did not reach commit", err)
	}
	r, path := windowFixture(t)
	if _, got, err := r.Run(t.Context(), false); err != nil || got.RowCount != 3 {
		t.Fatal(got, err)
	}
	dir := filepath.Dir(r.CSV)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWindowCrash$")
	cmd.Env = append(os.Environ(), "LAZYDB_WINDOW_CRASH_CHILD="+dir)
	output, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 71 {
		t.Fatal("unexpected child result", string(output), err)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatal("crash moved checkpoint", err)
	}
	r = testRequest(t, dir, "", "106")
	want, err := os.ReadFile(r.CSV)
	if err != nil || string(want) != "\"id\"\n\"104\"\n\"105\"\n" {
		t.Fatal("wrong CSV before checkpoint", string(want), err)
	}
	r.CSV = filepath.Join(dir, "retry.csv")
	if _, got, err := r.Run(t.Context(), false); err != nil || got.RowCount != 2 {
		t.Fatal(got, err)
	}
	if got, err := os.ReadFile(r.CSV); err != nil || !bytes.Equal(got, want) {
		t.Fatal("retry failed to replay unpublished window", err)
	}
}

func TestWindowParallelStartsAndFailedCommit(t *testing.T) {
	r, path := windowFixture(t)
	_, _, err := r.run(t.Context(), false, func(_ checkpoint, _ context.Context, _ *os.Root, _ string) error {
		r.CSV += ".other"
		if _, _, err := r.Run(t.Context(), false); !errors.Is(err, errBusy) {
			t.Fatalf("another writer started: %v", err)
		}
		if _, err := os.Stat(r.CSV); !os.IsNotExist(err) {
			t.Fatal("busy start created a file", err)
		}
		return errState
	})
	if err == nil || !strings.Contains(err.Error(), "not advanced") {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("checkpoint published after failure", err)
	}
	if plan, got, err := r.Run(t.Context(), false); err != nil || plan.Mode != "initial" || got.RowCount != 3 {
		t.Fatal(plan, got, err)
	}
}

func TestWindowPrivateState(t *testing.T) {
	r, path := windowFixture(t)
	if _, _, err := r.Run(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !private(info) {
			t.Fatal("unsafe checkpoint or lock")
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil || strings.Contains(entry.Name()+string(data), "private") || bytes.Contains(data, []byte("SELECT")) || bytes.Contains(data, []byte("WINDOW_DEMO")) || bytes.Contains(data, []byte(db.DemoDSN)) {
			t.Fatal("state exposed source data", err)
		}
	}
	r = testRequest(t, filepath.Dir(r.CSV), "", "106")
	refuse := func() {
		t.Helper()
		if _, _, err := r.Run(t.Context(), false); !errors.Is(err, errState) {
			t.Fatal("unsafe state accepted", err)
		}
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{dir, path, strings.TrimSuffix(path, ".json") + ".lock"} {
			info, _ := os.Stat(p)
			if err := os.Chmod(p, info.Mode().Perm()|0044); err != nil {
				t.Fatal(err)
			}
			refuse()
			if err := os.Chmod(p, info.Mode().Perm()); err != nil {
				t.Fatal(err)
			}
		}
	}
	data, _ := os.ReadFile(path)
	if err := os.WriteFile(path, bytes.Replace(data, []byte("104"), []byte("105"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	refuse()
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".bak", path); err == nil {
		refuse()
	}
}

func TestWindowReplacedLocalTarget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "source.db")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	dsn := config.SQLiteDSN(path)
	before, err := targetID(config.Connection{}, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".previous"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	after, err := targetID(config.Connection{}, dsn)
	if err != nil || before == after {
		t.Fatal("file replacement reused checkpoint identity", err)
	}
}
