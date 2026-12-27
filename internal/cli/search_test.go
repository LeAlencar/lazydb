package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestSearchCLI(t *testing.T) {
	out, _ := run(t, "", 0, "--demo", "search", "ORDERS", "--limit", "1", "--json")
	if want := `{"matches":[{"kind":"table","schema":"main","table":"orders","name":"orders"}],"truncated":true,"partial":false}`; strings.TrimSpace(out) != want {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, "--demo", "search", "missing", "orders")
	if strings.TrimSpace(out) != `{"matches":[],"truncated":false,"partial":false}` {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, "--demo", "search", "main", "ordcust", "--format", "table")
	for _, s := range []string{"index", "main", "orders_customer"} {
		if !strings.Contains(out, s) {
			t.Fatal(out)
		}
	}
	for _, args := range [][]string{{}, {" "}, {"main", ""}, {"a", "b", "c"}, {"orders", "--limit", "0"}} {
		_, stderr := run(t, "", 2, append([]string{"--demo", "search", "--json"}, args...)...)
		if !json.Valid([]byte(stderr)) {
			t.Fatal(stderr)
		}
	}
}

type missingIndexes struct{ db.Backend }

func (missingIndexes) ListIndexes(context.Context, string, string) ([]db.IndexInfo, error) {
	return nil, errors.New("index metadata unavailable")
}

func TestSearchPrinter(t *testing.T) {
	b, err := db.Open(t.Context(), db.DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var out bytes.Buffer
	p := printer{out: &out, width: 80}
	if err := p.search(t.Context(), missingIndexes{b}, []string{"customer_id"}, 1); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"column", "customer_id", "truncated", "partial"} {
		if !strings.Contains(out.String(), s) {
			t.Fatal(out.String())
		}
	}
	out.Reset()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := p.search(ctx, b, []string{"orders"}, 1); !errors.Is(err, context.Canceled) || out.Len() != 0 {
		t.Fatal(err, out.String())
	}
}
