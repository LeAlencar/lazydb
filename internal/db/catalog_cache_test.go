package db

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

type catalogReader struct {
	Backend
	calls atomic.Int32
	read  func(int32) ([]ColumnInfo, error)
}

func (b *catalogReader) DescribeTable(context.Context, string, string) ([]ColumnInfo, error) {
	return b.read(b.calls.Add(1))
}

func TestCatalogCacheKeysAndBudget(t *testing.T) {
	b := &catalogReader{read: func(call int32) ([]ColumnInfo, error) {
		return []ColumnInfo{{Name: fmt.Sprint(call)}}, nil
	}}
	c := NewCatalogCache(b)
	if _, ok := c.CachedColumnNames("A.B", "C"); ok || b.calls.Load() != 0 {
		t.Fatal("peek fetched missing metadata")
	}
	lookup := func(schema, table string, hit bool) {
		t.Helper()
		cols, cached, err := c.TableColumns(t.Context(), schema, table)
		if err != nil || cached != hit || len(cols) != 1 || cols[0].Name == "modified" {
			t.Fatalf("%s.%s: %+v hit=%v err=%v", schema, table, cols, cached, err)
		}
		cols[0].Name = "modified"
	}
	lookup("A.B", "C", false)
	cols, ok := c.CachedColumns("A.B", "C")
	if !ok || len(cols) != 1 || cols[0].Name != "1" {
		t.Fatal("cached descriptor missing", cols)
	}
	cols[0].Name = "modified"
	names, ok := c.CachedColumnNames("A.B", "C")
	if !ok || !slices.Equal(names, []string{"1"}) {
		t.Fatal("cached names missing", names)
	}
	names[0] = "modified"
	lookup("A", "B.C", false)
	lookup("A.B", "c", false)
	for i := 3; i < maxCatalogEntries; i++ {
		lookup("A", fmt.Sprint(i), false)
	}
	lookup("A.B", "C", true)
	lookup("A", "new", false)
	lookup("A.B", "C", true)
	lookup("A", "B.C", false)
	if len(c.entries) != maxCatalogEntries || b.calls.Load() != maxCatalogEntries+2 {
		t.Fatalf("entries=%d calls=%d", len(c.entries), b.calls.Load())
	}

	large := strings.Repeat("x", maxCatalogBytes/2)
	b.read = func(int32) ([]ColumnInfo, error) { return []ColumnInfo{{Default: large}}, nil }
	lookup("A", "large-1", false)
	lookup("A", "large-2", false)
	lookup("A", "large-1", false)
	large += large
	lookup("A", "oversize", false)
	lookup("A", "oversize", false)
	if c.bytes > maxCatalogBytes || len(c.entries) != 1 {
		t.Fatalf("retained %d bytes across %d entries", c.bytes, len(c.entries))
	}
}

func TestCatalogCacheFailuresAndEmptyResults(t *testing.T) {
	b := &catalogReader{read: func(call int32) ([]ColumnInfo, error) {
		if call == 1 {
			return nil, errors.New("unavailable")
		}
		return []ColumnInfo{}, nil
	}}
	c := NewCatalogCache(b)
	if _, err := c.DescribeTable(t.Context(), "s", "t"); err == nil {
		t.Fatal("ignored catalog failure")
	}
	for range 2 {
		cols, err := c.DescribeTable(t.Context(), "s", "t")
		if err != nil || cols == nil || len(cols) != 0 {
			t.Fatalf("empty lookup: %+v %v", cols, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, name := range []string{"t", "other"} {
		if _, err := c.DescribeTable(ctx, "s", name); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled lookup of %s: %v", name, err)
		}
	}
	if b.calls.Load() != 2 {
		t.Fatalf("got %d reads, want 2", b.calls.Load())
	}
}

func TestCatalogCacheConcurrentLookups(t *testing.T) {
	for _, mode := range []string{"share", "cancel owner", "cancel waiter", "discard"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				b := &catalogReader{read: func(call int32) ([]ColumnInfo, error) {
					if call == 1 {
						<-release // simulate a driver ignoring cancellation
					}
					return []ColumnInfo{{Name: fmt.Sprint(call)}}, nil
				}}
				c := NewCatalogCache(b)
				request := func(ctx context.Context, cache *CatalogCache) <-chan string {
					done := make(chan string, 1)
					go func() {
						cols, err := cache.DescribeTable(ctx, "s", "t")
						if err != nil {
							done <- err.Error()
						} else {
							done <- cols[0].Name
						}
					}()
					synctest.Wait()
					return done
				}
				owner, stop := context.WithCancel(t.Context())
				defer stop()
				waiter, cancel := context.WithCancel(t.Context())
				defer cancel()
				first, second := request(owner, c), request(waiter, c)
				if _, ok := c.CachedColumnNames("s", "t"); ok {
					t.Fatal("pending descriptor published before completion")
				}
				if _, ok := c.CachedColumns("s", "t"); ok {
					t.Fatal("peek returned an incomplete descriptor")
				}
				if b.calls.Load() != 1 || len(second) != 0 {
					t.Fatal("duplicate lookup bypassed the in-flight request")
				}
				wantFirst, wantSecond, wantCurrent := "1", "1", "1"
				switch mode {
				case "cancel owner":
					stop()
					wantFirst, wantSecond, wantCurrent = context.Canceled.Error(), "2", "2"
				case "cancel waiter":
					cancel()
					wantSecond = context.Canceled.Error()
				case "discard":
					c.Discard()
					c = NewCatalogCache(b)
					wantFirst, wantSecond, wantCurrent = context.Canceled.Error(), context.Canceled.Error(), "2"
					if got := <-request(t.Context(), c); got != wantCurrent {
						t.Fatal("replacement waited for a retired cache")
					}
				}
				synctest.Wait()
				if mode != "share" && len(second) == 0 {
					t.Fatal("cancellation did not release the waiter")
				}
				close(release)
				if got, other := <-first, <-second; got != wantFirst || other != wantSecond {
					t.Fatalf("owner=%q waiter=%q", got, other)
				}
				if got := <-request(t.Context(), c); got != wantCurrent || fmt.Sprint(b.calls.Load()) != wantCurrent {
					t.Fatalf("cached %q after %d calls", got, b.calls.Load())
				}
			})
		})
	}
}

func TestCatalogCacheRelationshipsAndFreshRows(t *testing.T) {
	ctx := t.Context()
	b, err := Open(ctx, sqliteFixture(t), false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c := NewCatalogCache(b)
	const parent = `p"arent`
	for range 3 {
		tables, err := c.ListTables(ctx, "")
		if err != nil || len(tables) != 3 || tables[0].Name != "child" {
			t.Fatalf("tables: %+v %v", tables, err)
		}
		indexes, err := c.ListIndexes(ctx, "main", "child")
		if err != nil || len(indexes) != 2 || !slices.Equal(indexes[0].Columns, []string{"y", "x"}) {
			t.Fatalf("indexes: %+v %v", indexes, err)
		}
		links, err := c.ListForeignKeys(ctx, "main", "child")
		if err != nil || len(links) != 1 || links[0].Columns[0] != "y" || links[0].References[0] != "b" {
			t.Fatalf("outgoing: %+v %v", links, err)
		}
		incoming, err := c.Incoming(ctx, "main", parent)
		if err != nil || len(incoming) != 1 || incoming[0].Columns[1] != "a" || incoming[0].References[1] != "x" {
			t.Fatalf("incoming: %+v %v", incoming, err)
		}
		tables[0].Name, indexes[0].Columns[0] = "", ""
		links[0].Columns[0], links[0].References[0] = "", ""
		incoming[0].Columns[1], incoming[0].References[1] = "", ""
	}

	links, _ := c.ListForeignKeys(ctx, "main", "child")
	for _, want := range []string{"first", "updated"} {
		r, err := c.RelatedRow(ctx, links[0], []string{"2", "1"})
		if err != nil || len(r.Rows) != 1 || r.Rows[0][0] != want {
			t.Fatalf("related row: %+v %v", r, err)
		}
		if _, hit, err := c.TableColumns(ctx, "main", parent); err != nil || !hit {
			t.Fatal("parent descriptor was not reused")
		}
		if _, err := b.ExecuteQuery(ctx, `UPDATE "p""arent" SET label = 'updated' WHERE a = 1`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.ExecuteQuery(ctx, `CREATE TABLE another (a INT, b INT, FOREIGN KEY (b,a) REFERENCES "p""arent")`); err != nil {
		t.Fatal(err)
	}
	cached, _ := c.Incoming(ctx, "main", parent)
	fresh, err := Incoming(ctx, b, "main", parent)
	if err != nil || len(cached) != 1 || len(fresh) != 2 {
		t.Fatalf("raw lookup used the browser cache: %+v %+v %v", cached, fresh, err)
	}
}
