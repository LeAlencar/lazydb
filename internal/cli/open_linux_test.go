package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// Exercise the real terminal and the cross-process handoff with no target,
// profile or data supplied to the viewer other than a private local ID.
func TestOpenAnalysisTerminal(t *testing.T) {
	if id := os.Getenv("LAZYDB_TEST_OPEN_PTY"); id != "" {
		os.Exit(Run(t.Context(), "test", []string{"open", id}, os.Stdin, os.Stdout, os.Stderr))
	}
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", "")
	input := `{"columns":["email","email","city"],"truncated":true,"rows":[` +
		strings.Repeat(`["hidden-first","hidden-second","Belém"],`, 20) + `["hidden-first",null,"LastRow"]]}`
	out, _ := run(t, input, 0, "analysis", "save", "--mask", "email", "--json")
	var saved struct{ ID string }
	if err := json.Unmarshal([]byte(out), &saved); err != nil || saved.ID == "" {
		t.Fatal(out)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOpenAnalysisTerminal$")
	cmd.Dir = os.Getenv("XDG_CONFIG_HOME")
	cmd.Env = []string{"HOME=" + cmd.Dir, "XDG_CONFIG_HOME=" + cmd.Dir, "LAZYDB_TEST_OPEN_PTY=" + saved.ID,
		"TERM=xterm-256color", "LAZYDB_REDUCE_MOTION=1", "LAZYDB_MOUSE=0", "GORACE=atexit_sleep_ms=0"}
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 12, Cols: 90})
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	var screen bytes.Buffer
	buf := make([]byte, 4096)
	jumped, quit := false, false
	for {
		n, err := master.Read(buf)
		screen.Write(buf[:n])
		if !jumped && bytes.Contains(screen.Bytes(), []byte("Belém")) {
			if _, err := master.Write([]byte("G")); err != nil {
				t.Fatal(err)
			}
			jumped = true
		}
		if !quit && bytes.Contains(screen.Bytes(), []byte("LastRow")) {
			if _, err := master.Write([]byte("q")); err != nil {
				t.Fatal(err)
			}
			quit = true
		}
		if err != nil {
			break
		}
	}
	if err := cmd.Wait(); err != nil || !jumped || !quit || strings.Contains(screen.String(), "hidden-") {
		t.Fatalf("handoff failed: %v, %q", err, screen.String())
	}
	for _, want := range []string{"PARTIAL", "1/21", "masked [0 1]", "Captured", "Expires", "[REDACTED]", "\x1b[?1049l"} {
		if !strings.Contains(screen.String(), want) {
			t.Fatalf("missing %q: %q", want, screen.String())
		}
	}
}
