package mcpserver

import (
	"context"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/db"
)

// Build the intersection anew for each call. Filtering the graph inputs
// also keeps hidden objects out of pagination, counts and indirect paths.
type policyCatalog struct {
	db.Backend
	tables  []db.TableInfo
	schemas map[string]bool
	visible map[catalog.Name]bool
}

func (p *Policy) scope(ctx context.Context, pool db.Backend) (db.Backend, error) {
	if p == nil || p.catalog == nil {
		return pool, nil
	}
	view := &policyCatalog{Backend: pool, schemas: make(map[string]bool), visible: make(map[catalog.Name]bool)}
	if len(p.catalog) == 0 {
		return view, nil
	}
	tables, err := pool.ListTables(ctx, "")
	if err != nil {
		return nil, errCatalog
	}
	for _, table := range tables {
		name := catalog.Name{Schema: table.Schema, Table: table.Name}
		if p.catalog[name] {
			view.tables = append(view.tables, table)
			view.visible[name] = true
			view.schemas[name.Schema] = true
		}
	}
	return view, nil
}

func (v *policyCatalog) ListSchemas(ctx context.Context) ([]string, error) {
	names, err := v.Backend.ListSchemas(ctx)
	if err != nil {
		return nil, errCatalog
	}
	var allowed []string
	for _, name := range names {
		if v.schemas[name] {
			allowed = append(allowed, name)
		}
	}
	return allowed, nil
}

func (v *policyCatalog) ListTables(_ context.Context, schema string) ([]db.TableInfo, error) {
	if schema != "" && !v.schemas[schema] {
		return nil, errCatalog
	}
	var allowed []db.TableInfo
	for _, t := range v.tables {
		if schema == "" || schema == t.Schema {
			allowed = append(allowed, t)
		}
	}
	return allowed, nil
}

func (v *policyCatalog) DescribeTable(ctx context.Context, schema, table string) ([]db.ColumnInfo, error) {
	if !v.visible[catalog.Name{Schema: schema, Table: table}] {
		return nil, errCatalog
	}
	return v.Backend.DescribeTable(ctx, schema, table)
}

func (v *policyCatalog) ListIndexes(ctx context.Context, schema, table string) ([]db.IndexInfo, error) {
	if !v.visible[catalog.Name{Schema: schema, Table: table}] {
		return nil, errCatalog
	}
	return v.Backend.ListIndexes(ctx, schema, table)
}

func (v *policyCatalog) ListForeignKeys(ctx context.Context, schema, table string) ([]db.ForeignKey, error) {
	if !v.visible[catalog.Name{Schema: schema, Table: table}] {
		return nil, errCatalog
	}
	return v.filterKeys(v.Backend.ListForeignKeys(ctx, schema, table))
}

func (v *policyCatalog) Incoming(ctx context.Context, schema, table string) ([]db.ForeignKey, error) {
	if !v.visible[catalog.Name{Schema: schema, Table: table}] {
		return nil, errCatalog
	}
	return v.filterKeys(db.Incoming(ctx, v.Backend, schema, table))
}

func (v *policyCatalog) filterKeys(keys []db.ForeignKey, err error) ([]db.ForeignKey, error) {
	if err != nil {
		return nil, errCatalog
	}
	allowed := []db.ForeignKey{}
	for _, k := range keys {
		if v.visible[catalog.Name{Schema: k.Schema, Table: k.Table}] {
			allowed = append(allowed, k)
		}
	}
	return allowed, nil
}
