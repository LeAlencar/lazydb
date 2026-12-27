package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExternalEditorTerminal(t *testing.T) {
	p := startTerminal(t, "--demo")
	// The editor must receive a real SIGINT. Keep the terminal until the
	// test observes the trap, then exit unsuccessfully with a changed file.
	const script = `set -eu
test -t 0 && test -t 1 && test -t 2 || exit 1
if ! test -f original; then
    cp "$1" original
    echo "SELECT 'discarded'" > "$1"
    trap 'echo INTERRUPTED; read -r reply; test "$reply" = return; exit 130' INT
    echo INTERRUPT_ME
    read -r line
    exit 1
fi
cmp -s original "$1"
echo "SELECT 'resumed'" > "$1"
`
	if err := os.WriteFile(filepath.Join(p.cmd.Dir, "editor"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	p.expect("revenue", "211.25", "› 101")
	p.send(":")
	p.expect("F5 run all", "revenue")
	p.send("\x07") // Ctrl+G
	p.expect("INTERRUPT_ME")
	if p.screen.IsAltScreen() {
		t.Fatal("editor did not get the primary screen")
	}
	p.send("\x03") // Ctrl+C in the editor
	p.expect("INTERRUPTED")
	p.send("return\r")
	p.expect("External editor", "cancelled or failed", "Draft unchanged.", "esc close")
	if !p.screen.IsAltScreen() {
		t.Fatal("lazydb did not reclaim the alternate screen")
	}
	p.send("\r")
	p.expect("SUM(total) AS revenue", "F5 run all", "211.25")
	p.send("\x07")
	p.expect("SELECT 'resumed'", "F5 run all", "211.25")
	p.quit()

	files, err := os.ReadDir(p.cmd.Dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasPrefix(f.Name(), "lazydb-editor-") {
			t.Fatal("private editor directory left behind")
		}
	}
}
