package cli

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/lealencar/lazydb/internal/config"
)

func TestDraftTerminalRejections(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	t.Setenv("DRAFT_UNSET", "")
	cfg := &config.Config{Connections: []config.Connection{
		{Name: "saved", Env: "DRAFT_UNSET"},
		{Name: "duplicate", Env: "DRAFT_UNSET"},
		{Name: "duplicate", Env: "DRAFT_UNSET"},
	}}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("ok.sql", []byte("SELECT 1"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("private.sql", []byte("SELECT 'private'\x1b[15~"), 0600); err != nil {
		t.Fatal(err)
	}
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"draft", "--demo"}, "piped stdin"},
		{[]string{"draft", "--demo", "-f", "-"}, "piped stdin"},
		{[]string{"draft", "--demo", "-f", "private.sql"}, "controls"},
		{[]string{"draft", "--demo", "-f", "missing-private.sql"}, "regular file"},
		{[]string{"draft", "--conn", "private", "-f", "ok.sql"}, "valid saved connection"},
		{[]string{"draft", "--conn", "duplicate", "-f", "ok.sql"}, "valid saved connection"},
		{[]string{"draft", "--conn", "saved", "-f", "ok.sql"}, "connection settings"},
	} {
		var stderr bytes.Buffer
		code := Run(ctx, "test", test.args, tty, tty, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), test.want) || strings.Contains(stderr.String(), "private") {
			t.Fatalf("%v: got %d %q", test.args, code, &stderr)
		}
	}
}
