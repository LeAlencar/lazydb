package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func TestQueryPageLocalKey(t *testing.T) {
	isolatedCLI(t)
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(filepath.Dir(path), "query-page.key")
	run(t, "", 0, "--demo", "query", "SELECT 1")
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("ordinary query touched paging key")
	}
	var wg sync.WaitGroup
	keys := make([][]byte, 8)
	for i := range keys {
		wg.Go(func() {
			key, err := pageKey()
			if err != nil || len(key) != 32 {
				t.Error("could not load paging key")
			}
			keys[i] = key
		})
	}
	wg.Wait()
	for _, key := range keys {
		if !bytes.Equal(keys[0], key) {
			t.Fatal("concurrent processes did not converge on one key")
		}
	}
	info, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("paging key is not private")
	}
	if err := os.WriteFile(path, []byte("private_value"), 0600); err != nil {
		t.Fatal(err)
	}
	_, msg := run(t, "SELECT * FROM orders ORDER BY id", 1, "--demo", "query", "--page")
	if strings.Contains(msg, "private_value") || strings.Contains(msg, path) {
		t.Fatal("paging key error exposed file contents or path")
	}
}

func TestQueryPagingChangedConnection(t *testing.T) {
	isolatedCLI(t)
	const sql = "SELECT * FROM items ORDER BY id"
	var token string
	for i := range 2 {
		t.Chdir(t.TempDir())
		const name = "db.sqlite"
		if err := os.WriteFile(name, nil, 0600); err != nil {
			t.Fatal(err)
		}
		b, err := db.Open(t.Context(), config.SQLiteDSN(name), false)
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range []string{"CREATE TABLE items(id INTEGER PRIMARY KEY)", "INSERT INTO items VALUES (1),(2)"} {
			if _, err := b.ExecuteQuery(t.Context(), stmt); err != nil {
				b.Close()
				t.Fatal(err)
			}
		}
		b.Close()
		if i == 0 {
			out, _ := run(t, sql, 0, "query", "--sqlite", name, "--page", "--limit", "1")
			var first struct {
				Next string `json:"next_page_token"`
			}
			if json.Unmarshal([]byte(out), &first) != nil || first.Next == "" {
				t.Fatal("expected next page")
			}
			token = first.Next
			continue
		}
		_, msg := run(t, sql, 1, "query", "--sqlite", name, "--page-token", token)
		if !strings.Contains(msg, "invalid or expired") || strings.Contains(msg, token) {
			t.Fatal("token was not bound to absolute SQLite path")
		}
	}
}
