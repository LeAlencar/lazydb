package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func neighborhoodDB(t *testing.T) db.Backend {
	t.Helper()
	path := filepath.Join(t.TempDir(), "context.db")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	dsn := config.SQLiteDSN(path)
	rw, err := db.Open(t.Context(), dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	defer rw.Close()
	for _, sql := range []string{
		`CREATE TABLE "Sale.order" (id INTEGER PRIMARY KEY, note TEXT DEFAULT 'private_default', parent INTEGER REFERENCES "sale.ORDER"(id), customer INTEGER REFERENCES Customers(id))`,
		`CREATE TABLE Customers (id INTEGER PRIMARY KEY, last_order INTEGER REFERENCES "Sale.order"(id))`,
		`CREATE TABLE items (id INTEGER PRIMARY KEY, sale INTEGER REFERENCES "Sale.order"(id), replacement INTEGER REFERENCES "Sale.order"(id))`,
		`CREATE TABLE details (item INTEGER REFERENCES items(id))`,
		`CREATE TABLE broken (k INTEGER REFERENCES unavailable(id))`,
		`CREATE VIEW report AS SELECT * FROM "Sale.order"`,
		`INSERT INTO "Sale.order" (id, note) VALUES (42, 'private_value')`,
	} {
		if _, err := rw.ExecuteQuery(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	ro, err := db.Open(t.Context(), dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ro.Close)
	return ro
}

func TestScopedContext(t *testing.T) {
	b := neighborhoodDB(t)
	for _, tc := range []struct {
		table        string
		depth, limit int
		names        []string
		total        int
		partial      bool
	}{
		{"Sale.order", 0, 1, []string{"Sale.order"}, 1, false},
		{"Sale.order", 1, 2, []string{"Sale.order", "Customers"}, 3, false},
		{"Sale.order", 2, 1, []string{"Sale.order"}, 3, true},
		{"Sale.order", 2, 5, []string{"Sale.order", "Customers", "items", "details"}, 4, false},
		{"details", 3, 10, []string{"details", "items", "Sale.order", "Customers"}, 4, false},
		{"report", 3, 10, []string{"report"}, 1, false},
		{"broken", 1, 10, []string{"broken"}, 1, true},
	} {
		got, err := Inspect(t.Context(), b, "", tc.table, tc.depth, tc.limit)
		if err != nil {
			t.Fatalf("%+v: %v", tc, err)
		}
		var names []string
		for _, table := range got.Tables {
			names = append(names, table.Table)
		}
		if got.Scope == nil || *got.Scope != (Scope{tc.table, tc.depth}) || got.Schema != "main" ||
			!slices.Equal(names, tc.names) || got.Total != tc.total || got.Partial != tc.partial ||
			got.Truncated != (tc.total > tc.limit) {
			t.Fatalf("for %+v got %+v", tc, got)
		}
		data, err := json.Marshal(got)
		if err != nil || strings.Contains(string(data), "private_") {
			t.Fatalf("unexpected data in snapshot: %s, %v", data, err)
		}
	}
}

func TestContextBoundaries(t *testing.T) {
	b := neighborhoodDB(t)
	for _, tc := range []struct {
		table        string
		depth, limit int
	}{
		{"Sale.order", -1, 1}, {"Sale.order", 4, 1}, {"Sale.order", 1, 0},
		{"", 1, 10001}, {"sale.order", 1, 1}, {"missing", 1, 1},
	} {
		if _, err := Inspect(t.Context(), b, "main", tc.table, tc.depth, tc.limit); err == nil {
			t.Errorf("accepted %+v", tc)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Inspect(ctx, b, "", "Sale.order", 2, 10); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := FindJoins(ctx, b, Name{"main", "Sale.order"}, Name{"main", "Customers"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
