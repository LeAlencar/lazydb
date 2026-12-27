package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestDisabled(t *testing.T) {
	t.Setenv(Environment, "")
	op := StartCLI(io.Discard, "query")
	op.Target("profile", false)
	op.Result(10, true)
	op.Finish(nil, false)
	if op != nil || op.Tool("query") != nil || op.Context(t.Context()) != t.Context() {
		t.Fatal("audit should be inert without opt-in")
	}
}

func TestAllowlist(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	t.Setenv(Environment, dir)
	op := StartCLI(io.Discard, "private_command")
	op.Target("private_profile", false)
	op.Finish(errors.New("private_error"), true)
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded, nil} {
		call := op.Tool("private_tool")
		call.Result(3, true)
		call.Finish(cause, true)
	}
	raw, err := os.ReadFile(filepath.Join(dir, current))
	if err != nil || bytes.Contains(raw, []byte("private")) {
		t.Fatal("missing log or untrusted field", err)
	}
	lines := bytes.Split(bytes.TrimSpace(raw), []byte("\n"))
	if len(lines) != 4 {
		t.Fatal(len(lines))
	}
	for i, status := range []string{"error", "cancelled", "timeout", "error"} {
		var r record
		var fields map[string]any
		if json.Unmarshal(lines[i], &r) != nil || json.Unmarshal(lines[i], &fields) != nil || len(fields) != 8 ||
			r.Timestamp.IsZero() || r.DurationMS < 0 || r.Status != status || r.Count != 0 || r.Truncated ||
			!strings.HasPrefix(r.Profile, "profile:") || r.Action != "unknown" {
			t.Errorf("unexpected record %s", lines[i])
		}
	}
}

func TestConcurrentRotation(t *testing.T) {
	// Share a real lock file between independent processes, each with
	// multiple in-flight calls, while crossing the rotation boundary.
	const child = "LAZYDB_TEST_AUDIT_WRITER"
	const workers, calls = 2, 24
	if value := os.Getenv(child); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil {
			t.Fatal(err)
		}
		op := StartCLI(os.Stderr, "mcp")
		var wg sync.WaitGroup
		for i := range calls {
			wg.Go(func() {
				call := op.Tool("query")
				call.Result(n*calls+i, true)
				call.Finish(nil, false)
			})
		}
		wg.Wait()
		return
	}
	dir := filepath.Join(t.TempDir(), "audit")
	// Leave room for exactly one new record, then require the old backup
	// to be replaced. Padding keeps the fixture valid JSON Lines.
	padding := append([]byte("{}"), bytes.Repeat([]byte(" "), maxBytes-3-240)...)
	if err := appendRecord(dir, append(padding, '\n')); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, previous), []byte("expired\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for n := range workers {
		wg.Go(func() {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestConcurrentRotation$")
			cmd.Env = append(os.Environ(), Environment+"="+dir, child+"="+strconv.Itoa(n))
			if out, err := cmd.CombinedOutput(); err != nil || bytes.Contains(out, []byte("warning")) {
				t.Errorf("writer failed: %v %s", err, out)
			}
		})
	}
	wg.Wait()
	seen := map[int]bool{}
	for _, name := range []string{previous, current} {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || len(raw) > maxBytes || !bytes.HasSuffix(raw, []byte("\n")) {
			t.Fatalf("%s size %d: %v", name, len(raw), err)
		}
		lines := bytes.Split(bytes.TrimSuffix(raw, []byte("\n")), []byte("\n"))
		if name == previous {
			if len(lines) != 2 || !bytes.Equal(lines[0], padding) {
				t.Fatal("unexpected rotation boundary")
			}
			lines = lines[1:]
		}
		for _, line := range lines {
			var r record
			if json.Unmarshal(line, &r) != nil || r.Action != "query" || r.Status != "ok" || !r.Truncated || seen[r.Count] {
				t.Fatalf("bad or duplicate record: %s", line)
			}
			seen[r.Count] = true
		}
	}
	if len(seen) != workers*calls {
		t.Fatalf("lost calls, got %d", len(seen))
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 3 {
		t.Fatal("unexpected files", entries, err)
	}
	if runtime.GOOS != "windows" {
		for name, want := range map[string]os.FileMode{"": 0700, current: 0600, previous: 0600, lockName: 0600} {
			if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Mode().Perm() != want {
				t.Errorf("expected mode %o for %q: %v %v", want, name, info, err)
			}
		}
	}
}

func TestUnsafeStorage(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "audit")
	if err := appendRecord("relative", []byte("{}\n")); err == nil {
		t.Fatal("accepted relative path")
	}
	for _, name := range []string{current, lockName} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := appendRecord(dir, []byte("{}\n")); err == nil {
			t.Fatalf("accepted directory as %s", name)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(dir, lockName)); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	target := filepath.Join(t.TempDir(), "unrelated")
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, link := range []func(string, string) error{os.Symlink, os.Link} {
		path := filepath.Join(dir, current)
		if err := link(target, path); err != nil {
			t.Fatal(err)
		}
		if err := appendRecord(dir, []byte("{}\n")); err == nil {
			t.Fatal("accepted link")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "keep" {
		t.Fatal("unrelated file changed", err)
	}
	if err := appendRecord(dir, []byte("{}\n")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(dir, current), dir} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, info.Mode().Perm()|0044); err != nil {
			t.Fatal(err)
		}
		if err := appendRecord(dir, []byte("{}\n")); err == nil {
			t.Fatal("accepted insecure permissions")
		}
		if err := os.Chmod(path, info.Mode().Perm()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAuditStorageRecovery(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv(Environment, dir)
	if err := appendRecord(dir, bytes.Repeat([]byte("\n"), maxBytes)); err != nil {
		t.Fatal(err)
	}
	// Block rotation without changing the active file.
	backup := filepath.Join(dir, previous)
	if err := os.Mkdir(backup, 0700); err != nil {
		t.Fatal(err)
	}
	var warning bytes.Buffer
	session := StartCLI(&warning, "mcp")
	for range 2 {
		session.Tool("query").Finish(nil, false)
	}
	if !json.Valid(warning.Bytes()) || bytes.Contains(warning.Bytes(), []byte(dir)) {
		t.Fatal("expected one generic warning", warning.String())
	}
	if err := os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	session.Tool("ping").Finish(nil, false)
	info, err := os.Stat(backup)
	if err != nil || info.Size() != maxBytes {
		t.Fatal("failed rotation lost data", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, current))
	if err != nil || !json.Valid(raw) || !bytes.Contains(raw, []byte(`"action":"ping"`)) {
		t.Fatal("logging did not recover", err)
	}
}
