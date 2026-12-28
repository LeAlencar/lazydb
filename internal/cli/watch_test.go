package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui"
)

func TestWatchSQLInput(t *testing.T) {
	const query = "SELECT '東京' AS city, ';' AS id;\n"
	name := filepath.Join(t.TempDir(), "query.sql")
	if err := os.WriteFile(name, []byte(query), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "-", name} {
		got, err := readSnapshotSQL("watch", path, strings.NewReader("\ufeff"+query))
		if got != query || err != nil {
			t.Fatal(got, err)
		}
	}
	for _, input := range []string{"", " \n", "private\x00", "private\xff", strings.Repeat("a", snapshotSQLBytes+1)} {
		if _, err := readSnapshotSQL("watch", "", strings.NewReader(input)); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal(err)
		}
	}
	if _, err := readSnapshotSQL("watch", filepath.Join(t.TempDir(), "private"), nil); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"DELETE FROM private", "SELECT 1; SELECT 'private'", "WITH x AS (DELETE FROM private RETURNING id) SELECT id FROM x",
		"SELECT id INTO private FROM orders", "SELECT id FROM private FOR UPDATE", "-- private",
	} {
		var out, stderr bytes.Buffer
		p := printer{out: &out, err: &stderr}
		if code := p.watch(t.Context(), nil, sql, options{dsn: db.DemoDSN}, nil); code != 2 || out.Len() != 0 || strings.Contains(stderr.String(), "private") || !strings.Contains(stderr.String(), "read-only") {
			t.Fatal("invalid watch SQL reached the viewer or leaked SQL")
		}
	}
}

func TestWatchStreamReadAndReconnect(t *testing.T) {
	opens := 0
	src := &watchSource{
		sql: "SELECT id, NULL AS value FROM orders ORDER BY id", limit: 2,
		open: func(ctx context.Context) (db.Backend, error) {
			opens++
			if opens == 2 {
				return nil, errors.New("disconnected")
			}
			return db.Open(ctx, db.DemoDSN, true)
		},
	}
	defer src.close()
	read := func() {
		t.Helper()
		data, err := src.read(t.Context())
		if err != nil || !data.Truncated || len(data.Rows) != 2 || !data.IsNull(1, 1) || data.Rows[0][0] != "101" {
			t.Fatalf("invalid bounded snapshot: %+v %v", data, err)
		}
	}
	read()
	read()
	if opens != 1 {
		t.Fatal("did not reuse healthy connection")
	}
	src.pool.Close()
	for range 2 {
		if data, err := src.read(t.Context()); err == nil || data != nil || src.pool != nil {
			t.Fatal("retained a failed connection or partial result")
		}
	}
	read()
	if opens != 3 {
		t.Fatal("did not reconnect")
	}
	src.sql = "DELETE FROM orders"
	if data, err := src.read(t.Context()); err == nil || data != nil {
		t.Fatal("driver allowed a write")
	}
}

func TestWatchStreamBudget(t *testing.T) {
	src := &watchSource{limit: watchMaxRows, open: func(ctx context.Context) (db.Backend, error) {
		return db.Open(ctx, db.DemoDSN, true)
	}}
	defer src.close()
	for _, sql := range []string{
		"SELECT 1" + strings.Repeat(", 1", watchMaxColumns),
		"SELECT 1 AS \"" + strings.Repeat("v", 257) + "\"",
		"SELECT printf('%016385d',1)",
		"WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<300) SELECT x, printf('%010000d',x) AS v FROM n",
	} {
		src.sql = sql
		if data, err := src.read(t.Context()); data != nil || !errors.Is(err, tui.ErrWatchSize) {
			t.Fatalf("expected size error, got %v", err)
		}
	}
	src.sql = "WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<520) SELECT x FROM n"
	src.limit = 512
	data, err := src.read(t.Context())
	if err != nil || !data.Truncated || len(data.Rows) != 512 || data.Rows[511][0] != "512" {
		t.Fatal("lost truncation at batch boundary", err)
	}
}
