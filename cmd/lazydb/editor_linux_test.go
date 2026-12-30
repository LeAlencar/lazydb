package main

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"testing"
)

// Wait on a buffered signal channel so an interrupt between printing
// the prompt and blocking cannot be lost in a shell's read builtin.
func TestEditorInterruptHelper(t *testing.T) {
	if os.Getenv("LAZYDB_TEST_PTY") != "1" {
		return
	}
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	fmt.Println("INTERRUPT_ME")
	<-interrupt
	signal.Stop(interrupt)
	fmt.Println("INTERRUPTED")
	var reply string
	if _, err := fmt.Scanln(&reply); err != nil || reply != "return" {
		t.Fatal("invalid editor handshake")
	}
	os.Exit(130)
}

func TestExternalEditorTerminal(t *testing.T) {
	p := startTerminal(t, "--demo")
	// The editor must receive a real SIGINT. Keep the terminal until the
	// test observes the signal, then exit unsuccessfully with a changed file.
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(executable, filepath.Join(p.cmd.Dir, "interrupt-helper")); err != nil {
		t.Fatal(err)
	}
	const script = `set -eu
test -t 0 && test -t 1 && test -t 2 || exit 1
if ! test -f original; then
    cp "$1" original
    echo "SELECT 'discarded'" > "$1"
    exec ./interrupt-helper -test.run='^TestEditorInterruptHelper$'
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
