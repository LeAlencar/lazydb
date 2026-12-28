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
		args := []string{"approvals", dir}
		if os.Getenv("LAZYDB_TEST_INTEGRATED") == "1" {
			args = []string{"activity", "--approvals", dir}
		}
		os.Exit(Run(t.Context(), "test", args, os.Stdin, os.Stdout, os.Stderr))
	}
	t.Run("standalone", func(t *testing.T) { approvalTerminal(t, false) })
	t.Run("activity", func(t *testing.T) { approvalTerminal(t, true) })
}

func approvalTerminal(t *testing.T, integrated bool) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_ACTIVITY", "") // The inbox also works without a publisher.
	dir, err := os.MkdirTemp("", "ldb-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestApprovalTerminal$")
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "XDG_CONFIG_HOME=" + os.Getenv("XDG_CONFIG_HOME"), "LAZYDB_TEST_APPROVAL_PTY=" + dir, "TERM=xterm-256color", "NO_COLOR=1", "GORACE=atexit_sleep_ms=0"}
	if integrated {
		cmd.Env = append(cmd.Env, "LAZYDB_TEST_INTEGRATED=1", "LAZYDB_REDUCE_MOTION=1")
	}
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
	if integrated {
		readUntil("4 Review")
		if _, err := master.Write([]byte("4")); err != nil {
			t.Fatal(err)
		}
		readUntil("Private inbox listening")
	} else {
		readUntil("Waiting for requests")
	}
	s, _ := approvalSession(t, dir, "--demo")
	done := beginReview(ctx, s, "query", map[string]any{"sql": "SELECT 7253"})
	if integrated {
		readUntil("v review")
		if strings.Contains(screen.String(), "7253") {
			t.Fatal("displayed SQL before opening a private review")
		}
		if _, err := master.Write([]byte("v")); err != nil {
			t.Fatal(err)
		}
	}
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
