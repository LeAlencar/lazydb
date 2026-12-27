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

// A pipe must supply only data. Give the viewer a real controlling terminal
// for keyboard input and require it to restore the primary screen on exit.
func TestRenderInteractiveTerminal(t *testing.T) {
	if mode := os.Getenv("LAZYDB_TEST_RENDER_PTY"); mode != "" {
		args := []string{"render", "--interactive", "--input", "csv", "--mask", "name"}
		if mode == "file" {
			args = append(args, "-f", "rows.csv", "--limit", "1")
		}
		os.Exit(Run(t.Context(), "test", args, os.Stdin, os.Stdout, os.Stderr))
	}
	for _, mode := range []string{"pipe", "file"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			input := "name,city\nprivate,Belém\n" + strings.Repeat("private,Tokyo\n", 200)
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRenderInteractiveTerminal$")
			cmd.Dir = dir
			cmd.Env = []string{"HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "LAZYDB_TEST_RENDER_PTY=" + mode, "TERM=xterm-256color", "LAZYDB_DSN=invalid", "GORACE=atexit_sleep_ms=0"}
			want := "truncated"
			if mode == "pipe" {
				cmd.Stdin = strings.NewReader(input)
				cmd.SysProcAttr = &syscall.SysProcAttr{Ctty: 1}
				want = "row 1/201"
			} else if err := os.WriteFile(dir+"/rows.csv", []byte(input), 0600); err != nil {
				t.Fatal(err)
			}
			master, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 12, Cols: 80})
			if err != nil {
				t.Fatal(err)
			}
			defer master.Close()
			var screen bytes.Buffer
			buf := make([]byte, 4096)
			sent := false
			for {
				n, err := master.Read(buf)
				screen.Write(buf[:n])
				if !sent && bytes.Contains(screen.Bytes(), []byte("[REDACTED]")) {
					_, err = master.Write([]byte("q"))
					if err != nil {
						t.Fatal(err)
					}
					sent = true
				}
				if err != nil {
					break
				}
			}
			if err := cmd.Wait(); err != nil {
				t.Fatalf("viewer: %v, context: %v", err, ctx.Err())
			}
			out := screen.String()
			if !sent || !strings.Contains(out, want) || !strings.Contains(out, "Belém") || !strings.Contains(out, "\x1b[?1049l") || strings.Contains(out, "private") || (mode == "file" && strings.Contains(out, "Tokyo")) {
				t.Fatalf("unexpected terminal transcript: %q", out)
			}
		})
	}
}
