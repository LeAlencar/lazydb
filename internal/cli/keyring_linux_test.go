package cli

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/creack/pty"
)

func TestKeyringTerminalInput(t *testing.T) {
	const dsn = "postgres://dummy:never_print@host.invalid/example"
	for _, cancel := range []bool{false, true} {
		isolatedKeyringCLI(t)
		master, tty, err := pty.Open()
		if err != nil {
			t.Skip("pseudo-terminals unavailable")
		}
		defer master.Close()
		defer tty.Close()
		state, err := term.GetState(tty.Fd())
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan int, 1)
		var out bytes.Buffer
		go func() {
			done <- Run(t.Context(), "test", []string{"connections", "add", "client", "--keyring"}, tty, &out, tty)
		}()
		// Enter the URL as soon as the prompt appears. The terminal must
		// already be private and must be restored after success or cancellation.
		const prompt = "Database URL (hidden) > "
		buf := make([]byte, len(prompt))
		if _, err := io.ReadFull(master, buf); err != nil || string(buf) != prompt {
			t.Fatal("missing terminal prompt")
		}
		end := "\r"
		if cancel {
			end = "\x03"
		}
		if _, err := io.WriteString(master, dsn+end); err != nil {
			t.Fatal(err)
		}
		select {
		case code := <-done:
			if (code == 0) == cancel {
				t.Fatal("wrong terminal result")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("terminal did not finish reading a single URL")
		}
		if after, err := term.GetState(tty.Fd()); err != nil || *after != *state {
			t.Fatal("terminal state was not restored")
		}
		tty.Close()
		terminal, _ := io.ReadAll(master)
		if strings.Contains(out.String()+string(terminal), "never_print") {
			t.Error("private terminal input was echoed")
		}
	}
}
