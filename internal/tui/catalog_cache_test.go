package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

type catalogCounts struct {
	schemas, tables, descriptions, indexes, keys int
}

type countingCatalog struct {
	db.Backend
	catalogCounts
	column string
}

func (*countingCatalog) Driver() string        { return "sqlite" }
func (*countingCatalog) DefaultSchema() string { return "main" }
func (*countingCatalog) Database() string      { return "same" }
func (*countingCatalog) Host() string          { return "local" }
func (*countingCatalog) Close()                {}

func (b *countingCatalog) ListSchemas(context.Context) ([]string, error) {
	b.schemas++
	return []string{"main"}, nil
}

func (b *countingCatalog) ListTables(context.Context, string) ([]db.TableInfo, error) {
	b.tables++
	return []db.TableInfo{{Schema: "main", Name: "orders"}}, nil
}

func (b *countingCatalog) DescribeTable(context.Context, string, string) ([]db.ColumnInfo, error) {
	b.descriptions++
	return []db.ColumnInfo{{Name: b.column}}, nil
}

func (b *countingCatalog) ListIndexes(context.Context, string, string) ([]db.IndexInfo, error) {
	b.indexes++
	return []db.IndexInfo{{Name: "by_customer"}}, nil
}

func (b *countingCatalog) ListForeignKeys(context.Context, string, string) ([]db.ForeignKey, error) {
	b.keys++
	return []db.ForeignKey{{Name: "customer", Schema: "main", Table: "customers", Columns: []string{b.column}, References: []string{"id"}}}, nil
}

func TestCatalogCacheSharedWithinLiveConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewWithDSN(&config.Config{}, "same")
		defer func() { m.Close() }()
		drive := func(cmd tea.Cmd) {
			t.Helper()
			for _, event := range tabReplies(cmd) {
				step(&m, event)
			}
		}
		search := func(name string) {
			t.Helper()
			drive(bind(m.workspace, m.openCatalog(name)))
			if len(m.picker.source) != 1 || m.picker.source[0].value != name {
				t.Fatalf("unexpected results for %s: %+v", name, m.picker.source)
			}
			m.closePicker()
		}
		complete := func(sql, fragment string) {
			t.Helper()
			m.queryeditor.SetQuery(sql)
			reply := m.completeSQL()().(response)
			matches := reply.msg.(queryeditor.CompletionMsg).Matches
			if len(matches.Items) == 0 || !strings.Contains(matches.Items[0].SQL, fragment) {
				t.Fatalf("missing %q in %+v", fragment, matches.Items)
			}
			step(&m, reply)
		}
		first := &countingCatalog{column: "account_id"}
		m.profileName = "one"
		drive(step(&m, connectionMsg{pool: first}))
		for range 2 {
			search(first.column)
			complete("SELECT * FROM orders WHERE acc", first.column)
			complete("SELECT * FROM orders JOIN ", "customers")
			reply := loadMetadataCmd(m.catalogCtx, m.metadata(), "main", "orders")().(response)
			if keys := reply.msg.(metadataMsg).keys; len(keys) != 1 || keys[0].Columns[0] != first.column {
				t.Fatalf("wrong relationship %+v", keys)
			}
		}
		if first.catalogCounts != (catalogCounts{1, 1, 1, 1, 1}) {
			t.Fatalf("search, completion and navigation repeated reads: %+v", first.catalogCounts)
		}

		// Same target and display label, different live profile and descriptor.
		m.addWorkspace("same")
		m.profileName = "two"
		second := &countingCatalog{column: "other_id"}
		drive(step(&m, connectionMsg{pool: second}))
		search(second.column)
		closed := m.catalog
		m.closeCurrent()
		if _, err := closed.DescribeTable(t.Context(), "main", "orders"); !errors.Is(err, context.Canceled) {
			t.Fatal("closed tab retained a usable cache")
		}
		search(first.column)
		if second.catalogCounts != (catalogCounts{1, 1, 1, 1, 0}) || first.descriptions != 1 {
			t.Fatalf("cross-profile reads: %+v %+v", first.catalogCounts, second.catalogCounts)
		}

		oldSearch := m.openCatalog(first.column)()
		m.queryeditor.SetQuery("SELECT * FROM orders WHERE acc")
		oldCompletion := m.completeSQL()()
		first.column = "renamed_id"
		drive(bind(m.workspace, m.loadSchemas()))
		step(&m, oldSearch)
		step(&m, oldCompletion)
		if m.picker != nil || m.queryeditor.Completing() || m.running != 0 {
			t.Fatal("a reply from before refresh revived the old picker or completion")
		}
		search(first.column)
		if first.catalogCounts != (catalogCounts{2, 2, 2, 2, 1}) {
			t.Fatalf("refresh did not replace catalog: %+v", first.catalogCounts)
		}
		first.column = "reconnected_id"
		drive(step(&m, connectionMsg{pool: first}))
		search(first.column)
		if first.descriptions != 3 {
			t.Fatal("reconnection reused the old descriptor")
		}
	})
}

func TestCatalogCacheSchemaAndPageChanges(t *testing.T) {
	cfg, _ := sessionFixture(t)
	m, dispatch := startSession(t, cfg)
	tbl := sidebar.TableSelectedMsg{Schema: "main", Table: "Inventory"}
	columns := func(want ...string) {
		t.Helper()
		g, _ := m.tableview.Record()
		if g.Data == nil || !slices.Equal(g.Data.Columns, want) {
			t.Fatalf("page has outdated columns: %+v", g.Data)
		}
		cols, hit, err := m.catalog.TableColumns(t.Context(), tbl.Schema, tbl.Table)
		if err != nil || !hit || !slices.EqualFunc(cols, want, func(c db.ColumnInfo, n string) bool { return c.Name == n }) {
			t.Fatalf("descriptor %+v, cached=%v err=%v", cols, hit, err)
		}
	}
	columns("ID", "Kind", "Note")
	// Change the live SELECT * header without using the editor. No stale
	// selection or old index response may overwrite the replacement.
	late := loadReplies(t, m, "Inventory", true)
	if _, err := m.pool.ExecuteQuery(t.Context(), "ALTER TABLE Inventory RENAME COLUMN Kind TO Category"); err != nil {
		t.Fatal(err)
	}
	old := m.catalog
	dispatch(step(m, tbl))
	for _, event := range late {
		dispatch(step(m, event))
	}
	if old == m.catalog || m.running != 0 {
		t.Fatal("changed page failed to replace the descriptor")
	}
	columns("ID", "Category", "Note")

	before := m.catalog
	m.focus(panelQuery)
	dispatch(startSQL(t, m, "SELECT 'DROP TABLE' AS label"))
	if m.catalog != before {
		t.Fatal("read-only SQL evicted the catalog")
	}
	stale := tabReplies(bind(m.workspace, m.loadSchemas()))[0]
	dispatch(startSQL(t, m, "/* change */ CREATE TABLE products (id INTEGER PRIMARY KEY)"))
	dispatch(step(m, stale))
	entries := m.sidebar.Schemas()
	products := db.TableInfo{Schema: "main", Name: "products"}
	if m.running != 0 || !slices.ContainsFunc(entries, func(e sidebar.SchemaEntry) bool {
		return e.Name == products.Schema && slices.Contains(e.Tables, products)
	}) {
		t.Fatalf("DDL lost to an older schema reply: %+v, running=%v", entries, m.running)
	}
	dispatch(startSQL(t, m, "ALTER TABLE Inventory ADD COLUMN price INTEGER"))
	m.focus(panelMain)
	cmd := step(m, tea.KeyPressMsg{Code: 'r'})
	dispatch(step(m, cmd()))
	columns("ID", "Category", "Note", "price")
	old = m.catalog
	dispatch(m.chooseEntry(paletteEntry{action: "refresh"}))
	if m.catalog == old {
		t.Fatal("palette refresh reused the cache")
	}
	columns("ID", "Category", "Note", "price")
	m.focus(panelQuery)
	dispatch(startSQL(t, m, "DROP TABLE Inventory"))
	if g, keys := m.tableview.Record(); g.Data != nil || len(keys) > 0 || m.running != 0 {
		t.Fatal("dropped table retained active records or relationships")
	}
}
