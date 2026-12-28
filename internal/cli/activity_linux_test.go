package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestActivityTerminal(t *testing.T) {
	if os.Getenv("LAZYDB_TEST_ACTIVITY_PTY") == "1" {
		os.Exit(Run(t.Context(), "test", []string{"activity"}, os.Stdin, os.Stdout, os.Stderr))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestActivityTerminal$")
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"HOME=" + cmd.Dir, "XDG_CONFIG_HOME=" + cmd.Dir, "LAZYDB_TEST_ACTIVITY_PTY=1", "TERM=xterm-256color", "NO_COLOR=1", "LAZYDB_REDUCE_MOTION=1", "GORACE=atexit_sleep_ms=0"}
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 10, Cols: 40})
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	var screen bytes.Buffer
	var sent, quit bool
	buf := make([]byte, 4096)
	for {
		n, err := master.Read(buf)
		screen.Write(buf[:n])
		if !sent && strings.Contains(screen.String(), "LAZYDB_ACTIVITY=1") {
			if _, err := master.Write([]byte("\t")); err != nil {
				t.Fatal(err)
			}
			sent = true
		}
		if !quit && strings.Contains(screen.String(), "local grants") {
			if _, err := master.Write([]byte("q")); err != nil {
				t.Fatal(err)
			}
			quit = true
		}
		if err != nil {
			break
		}
	}
	colors := regexp.MustCompile("\x1b\\[[0-9;]*(3[0-9]|4[0-9])m")
	if err := cmd.Wait(); err != nil || !quit || colors.Match(screen.Bytes()) || !strings.Contains(screen.String(), "\x1b[?1049l") {
		t.Fatalf("activity terminal: %v, %q", err, screen.String())
	}
}
