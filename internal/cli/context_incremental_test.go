package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/config"
)

func TestIncrementalContextCLI(t *testing.T) {
	isolatedCLI(t)
	path := schemaFile(t, "fixture", `
	CREATE TABLE same(id INTEGER PRIMARY KEY);
	CREATE TABLE "A.b"(id INT PRIMARY KEY, k INT REFERENCES same, qty INT, old TEXT DEFAULT 'private_default');
	INSERT INTO "A.b" VALUES(1,NULL,2,'private_row');
	CREATE VIEW retired AS SELECT 1 AS c;`)
	dir := t.TempDir()
	first, next := filepath.Join(dir, "first"), filepath.Join(dir, "next")
	form := readCommandHelp(t, "context").Forms[0]
	if form.Flags["snapshot"] == nil || form.Flags["since"] == nil {
		t.Fatal("missing snapshot options")
	}
	cold, _ := run(t, "", 0, "context", "--conn", "fixture", "--snapshot", first)
	checkHelpSchema(t, form.Result, cold, true)
	var rev catalog.Revision
	if json.Unmarshal([]byte(cold), &rev) != nil || rev.Version != 1 || rev.Total != 3 || rev.Partial || strings.Contains(cold, "private_") || strings.Contains(cold, path) {
		t.Fatal(cold)
	}
	blob, err := os.ReadFile(first)
	if err != nil || bytes.Contains(blob, []byte("retired")) || bytes.Contains(blob, []byte(path)) {
		t.Fatal("expected protected snapshot", err)
	}
	if info, err := os.Stat(first); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("snapshot must be private", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), `
		DROP VIEW retired;
		DROP TABLE "A.b";
		CREATE TABLE "A.b"(id INT PRIMARY KEY, k INT, qty TEXT NOT NULL, "é" TEXT DEFAULT 'private_new');
		CREATE VIEW recent AS SELECT qty FROM "A.b";`); err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, "", 0, "--conn", "fixture", "context", "main", "--since", first, "--snapshot", next, "--json")
	checkHelpSchema(t, form.Result, out, true)
	var d catalog.Delta
	if json.Unmarshal([]byte(out), &d) != nil || d.State != "changed" || d.Partial || len(d.Added) != 1 || d.Added[0].Table != "recent" || !d.Added[0].View ||
		!slices.Equal(d.Removed, []string{"retired"}) || len(d.Changed) != 1 || d.Changed[0].Table != "A.b" || strings.Contains(out, "private_") || strings.Contains(out, "same") {
		t.Fatal(out)
	}
	change := d.Changed[0]
	c := change.Columns
	if c == nil || len(c.Added) != 1 || c.Added[0].Name != "é" || len(c.Changed) != 1 || c.Changed[0].Name != "qty" || c.Changed[0].Type != "TEXT" || c.Changed[0].Nullable ||
		!slices.Equal(c.Removed, []string{"old"}) || change.Keys == nil || !slices.Equal(change.Keys.Removed, []string{"fk_0"}) {
		t.Fatal(out)
	}
	stable, _ := run(t, "", 0, "context", "--conn", "fixture", "--since", next)
	checkHelpSchema(t, form.Result, stable, true)
	if !strings.Contains(stable, `"state":"unchanged"`) || strings.Contains(stable, "recent") || strings.Contains(stable, `"tables"`) {
		t.Fatal(stable)
	}
	repeat, _ := run(t, "", 0, "context", "--conn", "fixture", "--since", first)
	if repeat != out {
		t.Fatal("baseline mutated after refresh")
	}
	_, msg := run(t, "", 1, "context", "--conn", "fixture", "--snapshot", first)
	if !strings.Contains(msg, "export_conflict") || strings.Contains(msg, first) {
		t.Fatal(msg)
	}
	if data, err := os.ReadFile(first); err != nil || !bytes.Equal(blob, data) {
		t.Fatal("overwrote existing baseline")
	}
}

func TestIncrementalContextBoundaries(t *testing.T) {
	isolatedCLI(t)
	dir := t.TempDir()
	first, next := filepath.Join(dir, "private_value"), filepath.Join(dir, "next")
	base := []string{"--demo", "context", "--table", "orders", "--depth", "1", "--json"}
	run(t, "", 0, append(base, "--snapshot", first)...)
	for _, args := range [][]string{
		{"context", "--demo"}, {"context", "--demo", "--table", "customers"}, {"context", "--demo", "--table", "orders", "--depth", "0"},
		{"context", "--demo", "--table", "orders", "--limit", "30"}, {"context", "private_value", "--demo", "--table", "orders"},
		{"context", "--sqlite", schemaFile(t, "other", "CREATE TABLE private_value(id INT)"), "--table", "orders"},
	} {
		_, msg := run(t, "", 1, append(args, "--since", first, "--snapshot", next)...)
		if strings.Contains(msg, "private_value") || !strings.Contains(msg, "invalid_input") || strings.Contains(msg, "orders") {
			t.Fatal(msg)
		}
	}
	for _, args := range [][]string{
		{"query", "--snapshot", next}, {"mcp", "--since", first}, {"--snapshot", next}, {"context", "--snapshot", "-"}, {"context", "--since="},
		{"context", "--since", first, "--snapshot", first}, {"context", "--snapshot", next, "--snapshot", next}, {"context", "--since", first, "--since", first},
		{"context", "--snapshot", next, "--format", "table"}, {"context", "--snapshot", next, "--table", "orders", "--budget", "500"},
		{"context", "--since", first, "--annotations", first},
	} {
		_, msg := run(t, "", 2, append([]string{"--demo"}, args...)...)
		if strings.Contains(msg, "private_value") {
			t.Fatal(msg)
		}
	}
	blob, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	blob[len(blob)-1] ^= 1
	for _, data := range [][]byte{blob, []byte("private_value"), make([]byte, maxContextBytes+100)} {
		if err := os.WriteFile(first, data, 0600); err != nil {
			t.Fatal(err)
		}
		_, msg := run(t, "", 1, append(base, "--since", first, "--snapshot", next)...)
		if !strings.Contains(msg, "invalid_input") || strings.Contains(msg, "private_value") {
			t.Fatal(msg)
		}
	}
	if _, err := os.Lstat(next); !os.IsNotExist(err) {
		t.Fatal("published invalid snapshot")
	}
}

func TestIncrementalContextPartialAndLocalKey(t *testing.T) {
	isolatedCLI(t)
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(filepath.Dir(path), "context.key")
	run(t, "", 0, "context", "--demo")
	if _, err := os.Lstat(key); !os.IsNotExist(err) {
		t.Fatal("normal context created a key")
	}
	dir := t.TempDir()
	first, next := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	args := []string{"--demo", "context", "--limit", "1"}
	run(t, "", 0, append(args, "--snapshot", first)...)
	out, _ := run(t, "", 0, append(args, "--since", first, "--snapshot", next)...)
	if !strings.Contains(out, `"state":"incomplete"`) || !strings.Contains(out, `"partial":true`) || !strings.Contains(out, `"truncated":true`) || strings.Contains(out, "removed") {
		t.Fatal(out)
	}
	if _, err := os.Lstat(next); !os.IsNotExist(err) {
		t.Fatal("advanced an incomplete delta")
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	run(t, "", 1, append(args, "--since", first)...)
	if _, err := os.Lstat(key); !os.IsNotExist(err) {
		t.Fatal("replaced missing key on read")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stdout, stderr bytes.Buffer
	if Run(ctx, "test", append(args, "--snapshot", next), nil, &stdout, &stderr) != 1 || stdout.Len() != 0 {
		t.Fatal("ignored cancellation")
	}
	if _, err := os.Lstat(next); !os.IsNotExist(err) {
		t.Fatal("published cancelled snapshot")
	}
}

func TestIncrementalContextPrivateFiles(t *testing.T) {
	isolatedCLI(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "private_value")
	run(t, "", 0, "--demo", "context", "--snapshot", file)
	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "link")
		if err := os.Symlink(file, link); err != nil {
			t.Fatal(err)
		}
		run(t, "", 1, "--demo", "context", "--since", link)
		run(t, "", 1, "--demo", "context", "--snapshot", link)
		if err := os.Chmod(file, 0644); err != nil {
			t.Fatal(err)
		}
		run(t, "", 1, "--demo", "context", "--since", file)
	}
	_, msg := run(t, "", 1, "--demo", "context", "--since", dir)
	if strings.Contains(msg, dir) || !strings.Contains(msg, "invalid_input") {
		t.Fatal(msg)
	}
}
