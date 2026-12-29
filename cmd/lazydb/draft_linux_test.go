package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
)

func TestDraftPipeTerminal(t *testing.T) {
	if os.Getenv("LAZYDB_TEST_PTY") == "1" {
		// Pass SQL through a pipe and leave the PTY for keyboard events.
		in, send, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := send.WriteString("--conn ignored\nSELECT name FROM customers WHERE customer_id = 2"); err != nil {
			t.Fatal(err)
		}
		send.Close()
		os.Stdin = in
	}
	p := startTerminal(t, "draft", "--demo")
	p.expect("demo / main", "› SQL *Draft 1", "--conn ignored", "customer_id = 2", "F5 or ctrl+enter")
	p.send(" + 1")
	p.expect("customer_id = 2 + 1")
	p.send("\x1b[15~") // F5
	p.expect("Akira", "ctrl+o browse")
	p.quit()
}

func TestDraftProfileTerminal(t *testing.T) {
	const draft = "SELECT 'Belém' AS city"
	if os.Getenv("LAZYDB_TEST_PTY") == "1" {
		cfg := &config.Config{
			History: true, Session: config.Session{Enabled: true, Drafts: true},
			Connections: []config.Connection{
				{Name: "other", Env: "MISSING"},
				{Name: "ledger", Driver: "sqlite", Database: "example.db", Production: true},
			},
			Clients: []config.Client{{Name: "shop", Profiles: []string{"ledger"}, Aliases: config.ClientAliases{"live": "ledger"}}},
		}
		if err := config.Save(cfg); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("example.db", nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("proposal.sql", []byte(draft), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p := startTerminal(t, "--conn", "shop/live", "draft", "-f", "proposal.sql")
	p.expect("PROD", "shop / ledger", "SQLite", "› SQL *Draft 1", draft, "F5 or ctrl+enter")
	p.send("\x1b[15~")
	p.expect("PROD Run SQL on production?", draft, "ctrl+y run", "esc cancel")
	p.send("\x1b")
	p.expect("› SQL *Draft 1", draft, "F5 or ctrl+enter")
	p.quit()
	for _, name := range []string{"session.json", "history.db"} {
		if _, err := os.Stat(filepath.Join(p.cmd.Dir, "lazydb", name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected %s after cancellation: %v", name, err)
		}
	}
}
