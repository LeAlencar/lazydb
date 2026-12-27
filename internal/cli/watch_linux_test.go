package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

// stdin carries SQL only. Send confirmation and cancellation through the
// controlling terminal and verify that a second read reaches the screen.
func TestWatchTerminal(t *testing.T) {
	if os.Getenv("LAZYDB_TEST_WATCH_PTY") == "1" {
		args := []string{"--demo", "watch", "--key", "id", "--interval", "1s", "--limit", "2"}
		os.Exit(Run(t.Context(), "test", args, os.Stdin, os.Stdout, os.Stderr))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWatchTerminal$")
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"HOME=" + cmd.Dir, "LAZYDB_TEST_WATCH_PTY=1", "TERM=xterm-256color", "NO_COLOR=1", "GORACE=atexit_sleep_ms=0"}
	cmd.Stdin = strings.NewReader("SELECT id, strftime('%Y-%m-%d %H:%M:%f','now') AS stamp FROM orders ORDER BY id")
	cmd.SysProcAttr = &syscall.SysProcAttr{Ctty: 1}
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 12, Cols: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	var screen bytes.Buffer
	buf := make([]byte, 4096)
	var started, quit bool
	for {
		n, err := master.Read(buf)
		screen.Write(buf[:n])
		if !started && bytes.Contains(screen.Bytes(), []byte("enter start")) {
			if _, err := master.Write([]byte("\r")); err != nil {
				t.Fatal(err)
			}
			started = true
		}
		if !quit && bytes.Contains(screen.Bytes(), []byte("~ edit")) {
			if _, err := master.Write([]byte("q")); err != nil {
				t.Fatal(err)
			}
			quit = true
		}
		if err != nil {
			break
		}
	}
	if err := cmd.Wait(); err != nil || !started || !quit {
		t.Fatalf("watch failed: %v (%v), %q", err, ctx.Err(), screen.String())
	}
	for _, want := range []string{"Review", "Incomplete", "101", "102", "\x1b[?1049l"} {
		if !strings.Contains(screen.String(), want) {
			t.Fatalf("missing %q in %q", want, screen.String())
		}
	}
}
