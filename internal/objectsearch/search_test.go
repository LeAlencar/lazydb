package objectsearch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestFindSQLite(t *testing.T) {
	b, err := db.Open(t.Context(), db.DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, tc := range []struct {
		term string
		want Match
	}{
		{"ORDERS", Match{"table", "main", "orders", "orders"}},
		{"pndord", Match{"view", "main", "pending_orders", "pending_orders"}},
		{"cstid", Match{"column", "main", "orders", "customer_id"}},
		{"ordcust", Match{"index", "main", "orders", "orders_customer"}},
	} {
		got, err := Find(t.Context(), b, "", tc.term, 20)
		if err != nil || got.Partial || got.Truncated || !slices.Contains(got.Matches, tc.want) {
			t.Errorf("%q: got %+v, %v", tc.term, got, err)
		}
	}
	for _, args := range [][2]string{{"missing", "orders"}, {"main", "Marina"}} {
		got, err := Find(t.Context(), b, args[0], args[1], 20)
		if err != nil || got.Partial || got.Truncated || got.Matches == nil || len(got.Matches) != 0 {
			t.Errorf("%q: got %+v, %v", args, got, err)
		}
	}
}

// The nil embedded backend makes any call outside the three catalog methods fail.
type catalog struct {
	db.Backend
	tables                    []db.TableInfo
	listErr, colErr, indexErr error
	describes, indexes        int
	cancel                    context.CancelFunc
}

func (c *catalog) ListTables(context.Context, string) ([]db.TableInfo, error) {
	return c.tables, c.listErr
}

func (c *catalog) DescribeTable(context.Context, string, string) ([]db.ColumnInfo, error) {
	c.describes++
	if c.cancel != nil {
		c.cancel()
	}
	if c.colErr != nil {
		return nil, c.colErr
	}
	return []db.ColumnInfo{{Name: "UserID", Default: "private"}}, nil
}

func (c *catalog) ListIndexes(context.Context, string, string) ([]db.IndexInfo, error) {
	c.indexes++
	if c.indexErr != nil {
		return nil, c.indexErr
	}
	return []db.IndexInfo{{Name: "idx_UserID"}}, nil
}

func TestFindBoundsAndRanking(t *testing.T) {
	b := &catalog{}
	for i := range detailLimit {
		b.tables = append(b.tables, db.TableInfo{Schema: "Sales", Name: fmt.Sprintf("UserID_%03d", i)})
	}
	b.tables = append(b.tables, db.TableInfo{Schema: "Other", Name: "UserID", IsView: true})
	got, err := Find(t.Context(), b, "", "userid", 3)
	// Exact hits, including the last view and later columns, beat all the prefixes.
	want := []Match{
		{"view", "Other", "UserID", "UserID"},
		{"column", "Sales", "UserID_000", "UserID"},
		{"column", "Sales", "UserID_001", "UserID"},
	}
	if err != nil || !got.Partial || !got.Truncated || !slices.Equal(got.Matches, want) {
		t.Fatal(got, err)
	}
	if b.describes != detailLimit || b.indexes != detailLimit {
		t.Fatalf("got %d column and %d index lookups", b.describes, b.indexes)
	}
	got, err = Find(t.Context(), b, "", "private", 10000)
	if err != nil || !got.Partial || got.Truncated || len(got.Matches) != 0 || b.describes != 2*detailLimit || b.indexes != 2*detailLimit {
		t.Fatal(got, err)
	}
}

func TestFindIdentifiers(t *testing.T) {
	b := &catalog{tables: []db.TableInfo{{Schema: "Sales.Data", Name: "São Paulo"}}}
	got, err := Find(t.Context(), b, "", "SÃP", 1)
	if err != nil || got.Partial || got.Truncated || !slices.Equal(got.Matches, []Match{{"table", "Sales.Data", "São Paulo", "São Paulo"}}) {
		t.Fatal(got, err)
	}
	// Invalid requests must fail before opening the catalog.
	if _, err := Find(t.Context(), nil, "", " ", 10); err == nil {
		t.Fatal("accepted an empty term")
	}
	if _, err := Find(t.Context(), nil, "", "orders", 0); err == nil {
		t.Fatal("accepted a zero result limit")
	}
}

func TestFindIncompleteMetadata(t *testing.T) {
	denied := errors.New("unavailable")
	b := &catalog{tables: []db.TableInfo{{Schema: "A.B", Name: "T"}}, colErr: denied}
	got, err := Find(t.Context(), b, "A.B", "userid", 1)
	if err != nil || !got.Partial || got.Truncated || !slices.Equal(got.Matches, []Match{{"index", "A.B", "T", "idx_UserID"}}) {
		t.Fatal(got, err)
	}
	b.colErr, b.indexErr = nil, denied
	got, err = Find(t.Context(), b, "A.B", "userid", 1)
	if err != nil || !got.Partial || got.Truncated || !slices.Equal(got.Matches, []Match{{"column", "A.B", "T", "UserID"}}) {
		t.Fatal(got, err)
	}
	b.listErr = denied
	if _, err := Find(t.Context(), b, "", "userid", 1); !errors.Is(err, denied) {
		t.Fatal(err)
	}
}

func TestFindCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := &catalog{tables: []db.TableInfo{{Schema: "main", Name: "UserID"}}, cancel: cancel}
	if got, err := Find(ctx, b, "", "user", 10); !errors.Is(err, context.Canceled) || len(got.Matches) != 0 || b.indexes != 0 {
		t.Fatal(got, err, b.indexes)
	}
	if _, err := Find(ctx, nil, "", "user", 10); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	b.cancel, b.indexErr = nil, fmt.Errorf("catalog: %w", context.DeadlineExceeded)
	if _, err := Find(t.Context(), b, "", "user", 10); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
