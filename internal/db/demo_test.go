package db

import (
	"context"
	"testing"
	"time"
)

func TestDemoReplacementConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	b, err := Open(ctx, DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	// Force a new physical connection even if the driver changes when it
	// discards interrupted connections.
	pool := b.(*sqliteBackend).db
	pool.SetMaxIdleConns(0)
	conn, err := pool.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var count int
	if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM orders").Scan(&count); err != nil || count != 7 {
		t.Fatalf("orders on replacement connection: %d, %v", count, err)
	}
	var readOnly bool
	if err := conn.QueryRowContext(ctx, "PRAGMA query_only").Scan(&readOnly); err != nil || !readOnly {
		t.Fatalf("query_only on replacement connection: %t, %v", readOnly, err)
	}
	if _, err := conn.ExecContext(ctx, "CREATE TEMP TABLE scratch (id)"); err == nil {
		t.Fatal("replacement connection allows writes")
	}
}
