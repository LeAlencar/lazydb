package db

import (
	"container/list"
	"context"
	"slices"
	"sync"
)

// CatalogCache is one interactive connection's catalog between refreshes.
// Keep the actual Backend for data access, validation and non-interactive
// requests. Only the metadata methods below reuse successful reads.
type CatalogCache struct {
	Backend
	mu      sync.Mutex
	entries map[catalogKey]*catalogEntry
	lru     list.List
	bytes   int
}

// Leave room for a full search (two lookups per relation for 100 relations)
// and concurrently browsed tables. A large result is still returned in full.
const (
	maxCatalogEntries = 256
	maxCatalogBytes   = 8 << 20
)

type catalogKey struct {
	kind, schema, table string
}

type catalogEntry struct {
	owner context.Context
	done  chan struct{}
	rows  any
	pos   *list.Element
	bytes int
}

func NewCatalogCache(pool Backend) *CatalogCache {
	return &CatalogCache{Backend: pool, entries: make(map[catalogKey]*catalogEntry)}
}

func (c *CatalogCache) Close() {
	c.Discard()
	c.Backend.Close()
}

// Discard retires this snapshot, including commands that haven't started
// yet. The workspace owns the connection and can start a new snapshot on it.
func (c *CatalogCache) Discard() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, entry := range c.entries {
		if entry.done != nil {
			close(entry.done)
		}
	}
	c.entries = nil
	c.lru.Init()
	c.bytes = 0
}

func (c *CatalogCache) evict() {
	last := c.lru.Back()
	key := c.lru.Remove(last).(catalogKey)
	c.bytes -= c.entries[key].bytes
	delete(c.entries, key)
}

// Coalesce simultaneous misses without tying the waiter's lifetime to the
// first caller's deadline. A cancelled owner cannot publish a late reply.
func lookupCatalog[T any](ctx context.Context, c *CatalogCache, key catalogKey, read func() ([]T, error)) ([]T, bool, error) {
	var pending *catalogEntry
	for {
		c.mu.Lock()
		if err := ctx.Err(); err != nil {
			c.mu.Unlock()
			return nil, false, err
		}
		if c.entries == nil {
			c.mu.Unlock()
			return nil, false, context.Canceled
		}
		if entry := c.entries[key]; entry != nil {
			if entry.done == nil {
				c.lru.MoveToFront(entry.pos)
				c.mu.Unlock()
				rows, _ := cloneCatalog(entry.rows.([]T))
				if err := ctx.Err(); err != nil {
					return nil, false, err
				}
				return rows, true, nil
			}
			if entry.owner.Err() == nil {
				done, owner := entry.done, entry.owner
				c.mu.Unlock()
				select {
				case <-ctx.Done():
					return nil, false, ctx.Err()
				case <-owner.Done():
				case <-done:
				}
				continue
			}
			close(entry.done)
			delete(c.entries, key)
		}
		if len(c.entries) == maxCatalogEntries && c.lru.Len() > 0 {
			c.evict()
		}
		// Bypass retention if every slot is already in flight.
		if len(c.entries) < maxCatalogEntries {
			pending = &catalogEntry{owner: ctx, done: make(chan struct{})}
			c.entries[key] = pending
		}
		c.mu.Unlock()
		break
	}

	rows, err := read()
	var snapshot []T
	var size int
	if pending != nil && err == nil && ctx.Err() == nil {
		snapshot, size = cloneCatalog(rows)
		size += len(key.schema) + len(key.table)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil || pending != nil && c.entries[key] != pending {
		return nil, false, context.Canceled
	}
	if ctx.Err() != nil {
		rows, err = nil, ctx.Err()
	}
	if pending == nil {
		return rows, false, err
	}
	close(pending.done)
	if err != nil || size > maxCatalogBytes {
		delete(c.entries, key)
		return rows, false, err
	}
	for c.bytes+size > maxCatalogBytes {
		c.evict()
	}
	c.bytes += size
	*pending = catalogEntry{rows: snapshot, bytes: size, pos: c.lru.PushFront(key)}
	return rows, false, nil
}

// Copy both directions so callers can sort or edit even composite keys.
// Budget text and conservative allowances for headers and slice storage.
func cloneCatalog[T any](src []T) ([]T, int) {
	out := slices.Clone(src)
	n := 128 + 128*cap(out)
	columns := func(names []string) []string {
		cols := slices.Clone(names)
		n += 16 * cap(cols)
		for _, col := range cols {
			n += len(col)
		}
		return cols
	}
	switch rows := any(out).(type) {
	case []string:
		for _, name := range rows {
			n += len(name)
		}
	case []TableInfo:
		for _, t := range rows {
			n += len(t.Schema) + len(t.Name)
		}
	case []ColumnInfo:
		for _, c := range rows {
			n += len(c.Name) + len(c.DataType) + len(c.Default)
		}
	case []IndexInfo:
		for i := range rows {
			n += len(rows[i].Name)
			rows[i].Columns = columns(rows[i].Columns)
		}
	case []ForeignKey:
		for i := range rows {
			n += len(rows[i].Name) + len(rows[i].Schema) + len(rows[i].Table)
			rows[i].Columns = columns(rows[i].Columns)
			rows[i].References = columns(rows[i].References)
		}
	}
	return out, n
}

func (c *CatalogCache) ListSchemas(ctx context.Context) ([]string, error) {
	rows, _, err := lookupCatalog(ctx, c, catalogKey{kind: "schemas"}, func() ([]string, error) {
		return c.Backend.ListSchemas(ctx)
	})
	return rows, err
}

func (c *CatalogCache) ListTables(ctx context.Context, schema string) ([]TableInfo, error) {
	rows, _, err := lookupCatalog(ctx, c, catalogKey{"tables", schema, ""}, func() ([]TableInfo, error) {
		return c.Backend.ListTables(ctx, schema)
	})
	return rows, err
}

func (c *CatalogCache) DescribeTable(ctx context.Context, schema, table string) ([]ColumnInfo, error) {
	rows, _, err := c.TableColumns(ctx, schema, table)
	return rows, err
}

// Peek without starting or waiting for a lookup or changing eviction order.
// Completed snapshots are immutable. Public callers get their own slices.
func (c *CatalogCache) cachedColumns(schema, table string) ([]ColumnInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[catalogKey{"columns", schema, table}]
	if entry == nil || entry.done != nil {
		return nil, false
	}
	return entry.rows.([]ColumnInfo), true
}

// CachedColumns returns only metadata already available in this snapshot.
func (c *CatalogCache) CachedColumns(schema, table string) ([]ColumnInfo, bool) {
	cols, ok := c.cachedColumns(schema, table)
	return slices.Clone(cols), ok
}

func (c *CatalogCache) CachedColumnNames(schema, table string) ([]string, bool) {
	cols, ok := c.cachedColumns(schema, table)
	if !ok {
		return nil, false
	}
	names := make([]string, len(cols))
	for i, col := range cols {
		names[i] = col.Name
	}
	return names, true
}

// TableColumns also reports whether a live page used a cached descriptor.
func (c *CatalogCache) TableColumns(ctx context.Context, schema, table string) ([]ColumnInfo, bool, error) {
	return lookupCatalog(ctx, c, catalogKey{"columns", schema, table}, func() ([]ColumnInfo, error) {
		return c.Backend.DescribeTable(ctx, schema, table)
	})
}

func (c *CatalogCache) ListIndexes(ctx context.Context, schema, table string) ([]IndexInfo, error) {
	rows, _, err := lookupCatalog(ctx, c, catalogKey{"indexes", schema, table}, func() ([]IndexInfo, error) {
		return c.Backend.ListIndexes(ctx, schema, table)
	})
	return rows, err
}

func (c *CatalogCache) ListForeignKeys(ctx context.Context, schema, table string) ([]ForeignKey, error) {
	rows, _, err := lookupCatalog(ctx, c, catalogKey{"outgoing", schema, table}, func() ([]ForeignKey, error) {
		return c.Backend.ListForeignKeys(ctx, schema, table)
	})
	return rows, err
}

func (c *CatalogCache) Incoming(ctx context.Context, schema, table string) ([]ForeignKey, error) {
	rows, _, err := lookupCatalog(ctx, c, catalogKey{"incoming", schema, table}, func() ([]ForeignKey, error) {
		return Incoming(ctx, c.Backend, schema, table)
	})
	return rows, err
}
