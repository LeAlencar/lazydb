package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/lealencar/lazydb/internal/config"
)

func TestSetupTerminal(t *testing.T) {
	if os.Getenv("LAZYDB_TEST_SETUP_PTY") == "1" {
		os.Exit(Run(t.Context(), "test", []string{"setup"}, os.Stdin, os.Stdout, os.Stderr))
	}
	for _, tc := range []struct{ name, key, result string }{
		{"cancel", "\x03", "Nothing saved"},
		{"save", "p\x19", "ping --json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolatedCLI(t)
			path, err := config.Path()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSetupTerminal$")
			cmd.Dir = t.TempDir()
			cmd.Env = []string{
				"HOME=" + cmd.Dir, "XDG_CONFIG_HOME=" + os.Getenv("XDG_CONFIG_HOME"), "PATH=" + cmd.Dir,
				"LAZYDB_TEST_SETUP_PTY=1", "TERM=xterm-256color", "NO_COLOR=1", "GORACE=atexit_sleep_ms=0",
				"DATABASE_URL=do_not_emit", "LAZYDB_AUDIT_DIR=" + filepath.Join(cmd.Dir, "audit"),
			}
			master, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 80, Rows: 24})
			if err != nil {
				t.Fatal(err)
			}
			defer master.Close()

			// Send input only when the corresponding screen has appeared.
			steps := []struct{ prompt, input string }{
				{"Enter select", "jj\r"},
				{"New profile name", "orders\r"},
				{"variable that holds", "DATABASE_URL\r"},
				{"Ctrl+Y save", tc.key},
			}
			var screen bytes.Buffer
			buf := make([]byte, 4096)
			for {
				n, err := master.Read(buf)
				screen.Write(buf[:n])
				if len(steps) != 0 && strings.Contains(screen.String(), steps[0].prompt) {
					if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
						t.Fatal("modified config before confirmation")
					}
					if _, err := master.Write([]byte(steps[0].input)); err != nil {
						t.Fatal(err)
					}
					steps = steps[1:]
				}
				if err != nil {
					break
				}
			}
			if err := cmd.Wait(); err != nil || len(steps) != 0 || !strings.Contains(screen.String(), tc.result) || !strings.Contains(screen.String(), "\x1b[?1049l") || strings.Contains(screen.String(), "do_not_emit") {
				t.Fatalf("wizard failed: %v (%v), %q", err, ctx.Err(), screen.String())
			}
			if _, err := os.Stat(filepath.Join(cmd.Dir, "audit")); !os.IsNotExist(err) {
				t.Fatal("setup touched audit storage")
			}
			if tc.name == "cancel" {
				if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
					t.Fatal("cancel created configuration")
				}
				return
			}
			cfg, err := config.Load()
			if err != nil || len(cfg.Connections) != 1 || cfg.Connections[0] != (config.Connection{Name: "orders", Env: "DATABASE_URL", Production: true}) || cfg.ActiveConnIndex != -1 {
				t.Fatal("first profile was saved incorrectly")
			}
		})
	}
}
