package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// Run the operator command on its own controlling terminal. Only the SDK
// exchanges data with the server. No terminal escapes may enter stdio.
func TestApprovalTerminal(t *testing.T) {
	if dir := os.Getenv("LAZYDB_TEST_APPROVAL_PTY"); dir != "" {
		os.Exit(Run(t.Context(), "test", []string{"approvals", dir}, os.Stdin, os.Stdout, os.Stderr))
	}
	isolatedCLI(t)
	dir, err := os.MkdirTemp("", "ldb-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestApprovalTerminal$")
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "LAZYDB_TEST_APPROVAL_PTY=" + dir, "TERM=xterm-256color", "NO_COLOR=1", "GORACE=atexit_sleep_ms=0"}
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	var screen bytes.Buffer
	readUntil := func(prompt string) {
		t.Helper()
		buf := make([]byte, 4096)
		for !strings.Contains(screen.String(), prompt) {
			n, err := master.Read(buf)
			screen.Write(buf[:n])
			if err != nil {
				t.Fatalf("missing terminal prompt %q, context %v, screen %q", prompt, ctx.Err(), screen.String())
			}
		}
	}
	readUntil("Waiting for requests")
	s, _ := approvalSession(t, dir, "--demo")
	done := beginReview(ctx, s, "query", map[string]any{"sql": "SELECT 7253"})
	readUntil("7253")
	if _, err := master.Write([]byte("a\r")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(finishReview(t, done, true), "7253") {
		t.Fatal("operator approval failed")
	}
	if _, err := master.Write([]byte("q")); err != nil {
		t.Fatal(err)
	}
	readUntil("\x1b[?1049l")
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) > 0 {
		t.Fatal("inbox left files behind")
	}
}
