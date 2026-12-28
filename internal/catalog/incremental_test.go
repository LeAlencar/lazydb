package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

// Only metadata methods are implemented. Any application read would panic.
type revisionCatalog struct {
	db.Backend
	driver string
	tables []db.TableInfo
	cols   map[string][]db.ColumnInfo
	keys   map[string][]db.ForeignKey
}

func (b revisionCatalog) Driver() string        { return b.driver }
func (b revisionCatalog) DefaultSchema() string { return "s" }
func (b revisionCatalog) ListTables(context.Context, string) ([]db.TableInfo, error) {
	return b.tables, nil
}
func (b revisionCatalog) DescribeTable(_ context.Context, _, name string) ([]db.ColumnInfo, error) {
	return b.cols[name], nil
}
func (b revisionCatalog) ListForeignKeys(_ context.Context, _, name string) ([]db.ForeignKey, error) {
	return b.keys[name], nil
}

func revisionFixture() revisionCatalog {
	return revisionCatalog{
		driver: "sqlite",
		tables: []db.TableInfo{{Schema: "s", Name: "Z"}, {Schema: "s", Name: "A.b"}},
		cols: map[string][]db.ColumnInfo{
			"Z":   {{Name: "x"}, {Name: "y"}, {Name: "old"}},
			"A.b": {{Name: "id"}, {Name: "tenant"}},
		},
		keys: map[string][]db.ForeignKey{"Z": {
			{Name: "pair", Schema: "s", Table: "A.b", Columns: []string{"y", "x"}, References: []string{"id", "tenant"}},
			{Name: "old", Schema: "s", Table: "A.b", Columns: []string{"x"}, References: []string{"id"}},
		}},
	}
}

func TestIncrementalStableOrderAndRelationships(t *testing.T) {
	b := revisionFixture()
	cold, _, err := Refresh(t.Context(), b, "", "", 1, 2, nil)
	if err != nil || cold.Partial || cold.Version != 1 {
		t.Fatal(cold, err)
	}
	slices.Reverse(b.tables)
	slices.Reverse(b.cols["Z"])
	slices.Reverse(b.keys["Z"])
	now, d, err := Refresh(t.Context(), b, "s", "", 1, 2, &cold)
	if err != nil || !reflect.DeepEqual(now, cold) || d.State != "unchanged" || d.Partial || len(d.Added)+len(d.Changed)+len(d.Removed) != 0 {
		t.Fatal(now, d, err)
	}
	b.keys["Z"][0].Name = "new"
	b.keys["Z"][1].References = []string{"tenant", "id"}
	b.tables[1].IsView = true
	_, d, err = Refresh(t.Context(), b, "", "", 1, 2, &cold)
	if err != nil || d.State != "changed" || len(d.Changed) != 1 || !d.Changed[0].View || d.Changed[0].Columns != nil {
		t.Fatal(d, err)
	}
	keys := d.Changed[0].Keys
	if keys == nil || len(keys.Added) != 1 || keys.Added[0].Name != "new" || !slices.Equal(keys.Removed, []string{"old"}) || len(keys.Changed) != 1 ||
		keys.Changed[0].Name != "pair" || !slices.Equal(keys.Changed[0].Columns, []string{"y", "x"}) || !slices.Equal(keys.Changed[0].References, []string{"tenant", "id"}) {
		t.Fatal(keys)
	}
}

func TestIncrementalIncompleteOnEitherSide(t *testing.T) {
	b := revisionFixture()
	cold, _, err := Refresh(t.Context(), b, "", "", 1, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*revisionCatalog){
		func(b *revisionCatalog) {
			b.tables = append(b.tables, db.TableInfo{Schema: "s", Name: "B"})
			b.cols["B"] = []db.ColumnInfo{{Name: "ok"}}
		},
		func(b *revisionCatalog) { b.cols["Z"] = nil },
		func(b *revisionCatalog) { b.keys["Z"][0].References = []string{"id"} },
		func(b *revisionCatalog) { b.keys["Z"][0].References[0] = "missing" },
		func(b *revisionCatalog) { b.cols["Z"][1].Name = "x" },
		func(b *revisionCatalog) { b.keys["Z"][0].Name = "old" },
	} {
		partial := revisionFixture()
		mutate(&partial)
		after, forward, err := Refresh(t.Context(), partial, "", "", 1, 2, &cold)
		if err != nil {
			t.Fatal(err)
		}
		_, reverse, err := Refresh(t.Context(), b, "", "", 1, 2, &after)
		if err != nil {
			t.Fatal(err)
		}
		for _, delta := range []*Delta{forward, reverse} {
			if !delta.Partial || delta.State != "incomplete" || len(delta.Added)+len(delta.Changed)+len(delta.Removed) != 0 {
				t.Fatalf("inferred changes from an incomplete side: %+v", delta)
			}
		}
	}
	cold.Version++
	if _, d, err := Refresh(t.Context(), b, "", "", 1, 2, &cold); !errors.Is(err, ErrBaseline) || d != nil {
		t.Fatal("accepted an unknown snapshot version")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, d, err := Refresh(ctx, b, "", "", 1, 2, nil); !errors.Is(err, context.Canceled) || d != nil {
		t.Fatal("ignored cancellation")
	}
}

func TestIncrementalServerVisibility(t *testing.T) {
	b := revisionFixture()
	b.driver = "postgres"
	cold, _, err := Refresh(t.Context(), b, "", "", 1, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, hide := range []func(*revisionCatalog){
		func(b *revisionCatalog) { b.tables = b.tables[1:] },
		func(b *revisionCatalog) { b.cols["Z"] = b.cols["Z"][:2] },
		func(b *revisionCatalog) { b.keys["Z"] = b.keys["Z"][:1] },
	} {
		newer := revisionFixture()
		newer.driver = "postgres"
		hide(&newer)
		now, d, err := Refresh(t.Context(), newer, "", "", 1, 2, &cold)
		if !errors.Is(err, ErrBaseline) || d != nil || len(now.Tables) > 0 {
			t.Fatal("replayed old metadata after visibility loss")
		}
	}
}

func TestIncrementalPartialNeighborhood(t *testing.T) {
	b := neighborhoodDB(t)
	for _, table := range []string{"broken", "Sale.order"} {
		s, _, err := Refresh(t.Context(), b, "", table, 2, 1, nil)
		if err != nil || !s.Partial || s.Scope == nil {
			t.Fatal(s, err)
		}
		_, d, err := Refresh(t.Context(), b, "main", table, 2, 1, &s)
		if err != nil || d.State != "incomplete" || !d.Partial || d.Truncated != s.Truncated || len(d.Removed) > 0 {
			data, _ := json.Marshal(d)
			t.Fatal(string(data), err)
		}
	}
}

func TestIncrementalBoundsCombinedChangeCount(t *testing.T) {
	b := revisionFixture()
	b.tables = b.tables[1:]
	cold, _, err := Refresh(t.Context(), b, "", "", 1, 1, nil)
	if err != nil || cold.Truncated || cold.Partial {
		t.Fatal(cold, err)
	}
	b.tables[0].Name = "new"
	b.cols["new"] = []db.ColumnInfo{{Name: "x"}}
	now, d, err := Refresh(t.Context(), b, "", "", 1, 1, &cold)
	if err != nil || now.Truncated || !d.Truncated || !d.Partial || d.Count() != 0 || d.State != "incomplete" {
		t.Fatal(d, err)
	}
}
