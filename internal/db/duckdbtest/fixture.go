//go:build duckdb && cgo && (((linux || darwin) && (amd64 || arm64)) || (windows && amd64))

// Package duckdbtest creates isolated, closed files for read-only adapter tests.
package duckdbtest

import (
	"database/sql"
	"net/url"
	"path/filepath"
	"testing"

	_ "github.com/duckdb/duckdb-go/v2"
)

func File(t *testing.T) (dsn, path string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	path = filepath.Join(dir, "test data.duckdb")
	pool, err := sql.Open("duckdb", filepath.ToSlash(path)+"?threads=2&allow_persistent_secrets=false&autoload_known_extensions=false&autoinstall_known_extensions=false")
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.ExecContext(t.Context(), `
		CREATE TABLE items (id INTEGER PRIMARY KEY, label VARCHAR DEFAULT 'new', amount DECIMAL(20,3));
		INSERT INTO items VALUES (3, 'NULL', -1), (2, '', 0), (1, NULL, 12345678901234567.891);
		CREATE VIEW item_names AS SELECT id, label FROM items;
		CREATE SCHEMA "Sales Data";
		CREATE TABLE "Sales Data"."p""arent" ("id""x" INTEGER, "A,B" INTEGER, note VARCHAR, PRIMARY KEY("A,B","id""x"));
		INSERT INTO "Sales Data"."p""arent" VALUES (3,4,'last'), (1,2,'first'), (2,2,'middle');
		CREATE TABLE "Sales Data".child (x INTEGER, y INTEGER, FOREIGN KEY (y,x) REFERENCES "Sales Data"."p""arent"("A,B","id""x"));
		CREATE UNIQUE INDEX by_pair ON "Sales Data".child (y,x);
		INSERT INTO "Sales Data".child VALUES (1,2);`)
	closeErr := pool.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("DuckDB setup: %v, close: %v", err, closeErr)
	}
	return "duckdb:" + (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath(), path
}
