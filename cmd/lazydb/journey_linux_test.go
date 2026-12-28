package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFirstRunTerminal(t *testing.T) {
	p := startTerminal(t)
	p.expect("a Add a connection", "s Explore sample data", "q Quit")
	p.send("s")
	p.expect("READ ONLY", "› 101", "7 rows", "211.25", "ctrl+k palette", "/ find")
	p.send("/customers")
	p.expect("› main.customers", "enter open", "esc clear")
	p.send("\r")
	p.expect("› customers", "› 1 Marina São Paulo", "5 rows", "backspace back")
	p.send("/main.orders")
	p.expect("› main.orders", "enter open")
	p.send("\r")
	p.expect("› orders", "› 101", "7 rows", "RELATED")
	p.send("\x1b[B") // Down
	p.expect("› 102", "2/7", "João", "Belém")

	p.resize(32, 12)
	p.expect("› 102 2 154.25", "^K palette", "F7 columns")
	p.send("o")
	p.expect("› 2 João Belém", "1 row", `customer_id = "2"`, "esc clear", "^K palette")
	p.send("\x7f") // Backspace
	p.expect("main.orders", "› 102 2 154.25", "7 rows", "^K palette")
	p.resize(80, 24)
	p.expect("EXPLORER", "› orders", "› 102", "2/7", "João", "backspace back")

	p.send(":")
	p.expect("F1 help", "F5 run all")
	p.send("\x12SELECT name||'!' AS who FROM customers ORDER BY customer_id LIMIT 2") // Ctrl+R, then SQL
	p.expect("SELECT name||", "LIMIT 2")
	p.send("\x1b[15~") // F5
	p.expect("Results 2/2", "Marina!", "João!", "ctrl+o browse")
	p.send("\x0f") // Ctrl+O
	p.expect("› Marina!", "esc edit")

	openExport := func(path string) {
		t.Helper()
		p.send("\x0bexport sql results as csv") // Ctrl+K, then filter the palette
		p.expect("Command palette", "› Export SQL results as CSV", "enter select")
		p.send("\r")
		p.expect("Export CSV · SQL results", "2 rows complete", "F2 rerun original SQL", "existing files are protected", "enter review", "esc cancel")
		p.send(path)
		p.expect("> " + path)
	}
	reviewExport := func(path string) {
		t.Helper()
		p.send("\r")
		p.expect("Review CSV · SQL results", "2 rows complete", "Loaded snapshot only", `To "`+path+`"`, `#1 "who"`, "ctrl+y save snapshot")
	}
	openExport("cancel.csv")
	p.resize(32, 12)
	p.expect("Export CSV · SQL results", "2 rows complete", "> cancel.csv", "enter review esc cancel")
	reviewExport("cancel.csv")
	p.send("\x1b")
	p.expect("› Marina!", "esc edit", "F7 columns")
	p.resize(80, 24)
	p.expect("EXPLORER", "› Marina!", "esc edit", "SELECT name||")
	if _, err := os.Lstat(filepath.Join(p.cmd.Dir, "cancel.csv")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no file after cancelling export, got Lstat error %v", err)
	}

	existing := filepath.Join(p.cmd.Dir, "existing.csv")
	if err := os.WriteFile(existing, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	openExport("existing.csv")
	reviewExport("existing.csv")
	p.send("\x19") // Ctrl+Y
	p.expect("Export CSV · failed", "file exists", "esc close")
	if data, err := os.ReadFile(existing); err != nil || string(data) != "original" {
		t.Fatalf("expected existing file to stay intact, read %d bytes (error %v)", len(data), err)
	}
	p.send("\x1b")
	p.expect("› Marina!", "esc edit", "SELECT name||")
	openExport("new.csv")
	reviewExport("new.csv")
	path := filepath.Join(p.cmd.Dir, "new.csv")
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file created before confirmation, Lstat error %v", err)
	}
	p.send("\x19") // Ctrl+Y
	p.expect("Export complete", "2 rows saved to new.csv", "esc close")
	p.send("\x1b")
	p.expect("› Marina!", "esc edit", "SELECT name||")
	openExport("rerun.csv")
	p.send("\x1bOQ") // F2
	p.expect("Rerun SQL · read-only", "All matching rows", "F2 return to snapshot")
	p.send("\r")
	p.expect("Review CSV · SQL results", "SELECT name||'!' AS who FROM customers ORDER BY customer_id LIMIT 2", "ctrl+y rerun SQL + save")
	p.send("\x19")
	p.expect("Export complete", "2 rows (complete rerun) saved to rerun.csv")
	p.send("\x1b")
	p.expect("› Marina!", "esc edit", "SELECT name||")
	p.send("j")
	p.expect("› João!", "esc edit")
	p.quit()

	const want = "\"who\"\n\"Marina!\"\n\"João!\"\n"
	if data, err := os.ReadFile(path); err != nil || string(data) != want {
		t.Fatalf("expected the two demo results in CSV, read %d bytes (error %v)", len(data), err)
	}
	if data, err := os.ReadFile(filepath.Join(p.cmd.Dir, "rerun.csv")); err != nil || string(data) != want {
		t.Fatalf("expected the rerun to preserve the SQL limit, read %d bytes (error %v)", len(data), err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Fatalf("expected a private regular CSV with mode 0600, got %v", info.Mode())
	}
}
