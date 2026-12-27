package db

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// ParentQuery matches each source value to the corresponding target column.
func ParentQuery(key ForeignKey, values []string) (TableQuery, error) {
	if len(values) == 0 || len(values) != len(key.Columns) || len(values) != len(key.References) {
		return TableQuery{}, errors.New("incomplete foreign key")
	}
	v := TableQuery{}
	for i, col := range key.References {
		v.Filters = append(v.Filters, Filter{Column: col, Value: values[i]})
	}
	return v, nil
}

// RelatedRow reads at most two non-key fields from one parent row. Identifiers
// come from the catalog. Row values are always passed as driver parameters.
func RelatedRow(ctx context.Context, b Backend, key ForeignKey, values []string) (*QueryResult, error) {
	return relatedRow(ctx, b, b, key, values)
}

// RelatedRow reuses the parent descriptor but always queries the selected row.
func (c *CatalogCache) RelatedRow(ctx context.Context, key ForeignKey, values []string) (*QueryResult, error) {
	return relatedRow(ctx, c.Backend, c, key, values)
}

func relatedRow(ctx context.Context, b, catalog Backend, key ForeignKey, values []string) (*QueryResult, error) {
	v, err := ParentQuery(key, values)
	if err != nil {
		return nil, err
	}
	d, err := browserFor(b)
	if err != nil {
		return nil, err
	}
	columns, err := catalog.DescribeTable(ctx, key.Schema, key.Table)
	if err != nil {
		return nil, err
	}
	var fields []string
	for _, c := range columns {
		if slices.Contains(key.References, c.Name) {
			continue
		}
		fields = append(fields, d.quote(c.Name))
		if len(fields) == 2 {
			break
		}
	}
	if len(fields) == 0 {
		return nil, nil
	}
	from, args, err := d.from(key.Schema, key.Table, v.Filters)
	if err != nil {
		return nil, err
	}
	prefix, suffix := "SELECT ", " LIMIT 1"
	switch d.driver {
	case "sqlserver":
		prefix, suffix = "SELECT TOP (1) ", ""
	case "oracle":
		suffix = " FETCH FIRST 1 ROW ONLY"
	}
	return d.read(ctx, prefix+strings.Join(fields, ", ")+from+suffix, args, 1)
}
