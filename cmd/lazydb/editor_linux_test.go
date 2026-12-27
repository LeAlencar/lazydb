package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/kballard/go-shellquote"
)

// Use the binary entry point so this covers both the application's signal
// handler and Bubble Tea's release and restoration of a controlling terminal.
func TestExternalEditorTerminal(t *testing.T) {
	if os.Getenv("LAZYDB_TEST_EDITOR_PTY") == "1" {
		os.Args = []string{"lazydb", "--demo"}
		main()
	}
	dir := t.TempDir()
	editor := filepath.Join(dir, "editor")
	const script = `#!/bin/sh
set -eu
test -t 0 && test -t 1 && test -t 2 || exit 1
if ! test -f "$HOME/cancelled"; then
    echo "SELECT 'discarded'" > "$1"
    touch "$HOME/cancelled"
    echo INTERRUPT_ME
    read line
    exit 1
fi
grep -q revenue "$1"
echo "SELECT 'resumed'" > "$1"
`
	if err := os.WriteFile(editor, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestExternalEditorTerminal$")
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "TMPDIR=" + dir, "TERM=xterm-256color", "GORACE=atexit_sleep_ms=0",
		"LAZYDB_TEST_EDITOR_PTY=1", "LAZYDB_REDUCE_MOTION=1", "VISUAL=" + shellquote.Join(editor), "PATH=/bin:/usr/bin"}
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	var screen bytes.Buffer
	buf := make([]byte, 4096)
	for _, action := range []struct{ wait, send string }{
		{"revenue", ":\x07"},              // focus SQL and press Ctrl+G
		{"INTERRUPT_ME", "\x03"},          // Ctrl+C in the editor
		{"cancelled or failed", "\r\x07"}, // dismiss with Enter, then retry
		{"resumed", "\x03"},               // Ctrl+C in lazydb
	} {
		screen.Reset()
		for !bytes.Contains(screen.Bytes(), []byte(action.wait)) {
			n, err := master.Read(buf)
			if err != nil {
				t.Fatalf("waiting for %q: %v (context %v), screen %q", action.wait, err, ctx.Err(), screen.String())
			}
			screen.Write(buf[:n])
		}
		if _, err := master.Write([]byte(action.send)); err != nil {
			t.Fatal(err)
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}
