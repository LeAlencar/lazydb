package mcpserver

import (
	"context"
	"regexp"
	"strings"
	"sync"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
)

type tools struct {
	baseline *snapshotSlot
	reports  *reportService
	pool     db.Backend
	policy   *Policy
	pages    func() (*db.QueryPager, error)
}

func newTools(pool db.Backend, p *Policy, reports *reportService) tools {
	t := tools{pool: pool, policy: p, reports: reports, baseline: new(snapshotSlot)}
	if p == nil || p.tools["query"] {
		t.pages = sync.OnceValues(func() (*db.QueryPager, error) { return db.NewQueryPager(pool, nil) })
	}
	return t
}

type connection struct {
	Driver string `json:"driver"`
	Schema string `json:"schema"`
}

func (t tools) ping(context.Context, struct{}) (connection, error) {
	schema := t.pool.DefaultSchema()
	if view, ok := t.pool.(*policyCatalog); ok && !view.schemas[schema] {
		schema = ""
	}
	return connection{t.pool.Driver(), schema}, nil
}

type page struct {
	Limit  int `json:"limit,omitempty" jsonschema:"Maximum items to return."`
	Offset int `json:"offset,omitempty" jsonschema:"Number of items to skip, starting at zero."`
}

func window[T any](p page, items []T) ([]T, bool) {
	if p.Offset >= len(items) {
		return []T{}, false
	}
	items = items[p.Offset:]
	return items[:min(len(items), p.Limit)], len(items) > p.Limit
}

const errCatalog = toolError("could not read catalog, check names and permissions")

type schemaList struct {
	Schemas   []string `json:"schemas"`
	Truncated bool     `json:"truncated"`
}

func (t tools) schemas(ctx context.Context, args page) (schemaList, error) {
	names, err := t.pool.ListSchemas(ctx)
	if err != nil {
		return schemaList{}, errCatalog.causedBy(err)
	}
	names, more := window(args, names)
	return schemaList{names, more}, nil
}

type tableArgs struct {
	page
	Schema string `json:"schema,omitempty" jsonschema:"Exact schema name, or omit for all visible schemas."`
}

type tableList struct {
	Tables    []db.TableInfo `json:"tables"`
	Truncated bool           `json:"truncated"`
}

func (t tools) tables(ctx context.Context, args tableArgs) (tableList, error) {
	tables, err := t.pool.ListTables(ctx, args.Schema)
	if err != nil {
		return tableList{}, errCatalog.causedBy(err)
	}
	tables, more := window(args.page, tables)
	return tableList{tables, more}, nil
}

type describeArgs struct {
	Schema string `json:"schema,omitempty" jsonschema:"Exact schema name, or omit for the default schema."`
	Table  string `json:"table" jsonschema:"Exact table or view name, without the schema prefix."`
}

type description struct {
	Schema      string          `json:"schema"`
	Table       string          `json:"table"`
	Columns     []db.ColumnInfo `json:"columns"`
	Indexes     []db.IndexInfo  `json:"indexes"`
	ForeignKeys []db.ForeignKey `json:"foreign_keys"`
}

func (t tools) describe(ctx context.Context, args describeArgs) (description, error) {
	if args.Table == "" {
		return description{}, toolError("table name is required")
	}
	if args.Schema == "" {
		args.Schema = t.pool.DefaultSchema()
	}
	cols, err := t.pool.DescribeTable(ctx, args.Schema, args.Table)
	if err != nil || len(cols) == 0 {
		return description{}, errCatalog.causedBy(err)
	}
	indexes, err := t.pool.ListIndexes(ctx, args.Schema, args.Table)
	if err != nil {
		return description{}, errCatalog.causedBy(err)
	}
	keys, err := t.pool.ListForeignKeys(ctx, args.Schema, args.Table)
	if err != nil {
		return description{}, errCatalog.causedBy(err)
	}
	return description{args.Schema, args.Table, cols, indexes, keys}, nil
}

type queryArgs struct {
	SQL       string `json:"sql" jsonschema:"One read-only statement starting with SELECT, WITH or VALUES as supported by the driver. ClickHouse accepts SELECT only, without INTO, FORMAT, TOTALS or SETTINGS."`
	Limit     int    `json:"limit,omitempty" jsonschema:"Maximum rows to return."`
	Page      bool   `json:"page,omitempty" jsonschema:"Start paging SELECT columns FROM schema.table ORDER BY columns ending with the full non-null primary key. No other clauses. Returns next_page_token if truncated. Unavailable on ClickHouse."`
	PageToken string `json:"page_token,omitempty" jsonschema:"Continue with next_page_token and identical SQL in this session within 15 minutes. Implies page."`
}

type queryResult struct {
	Columns       []string    `json:"columns"`
	Rows          [][]*string `json:"rows"`
	RowCount      int         `json:"row_count"`
	Truncated     bool        `json:"truncated"`
	NextPageToken string      `json:"next_page_token,omitempty"`
}

// Exclude session and transaction commands even on engines where they are
// legal in read-only transactions. ReadQuery enforces the driver's SQL rules.
var queryStart = regexp.MustCompile(`(?i)^\s*(select|with|values)\b`)

func validateQuery(sql string) error {
	if !queryStart.MatchString(sql) || strings.ContainsRune(sql, 0) {
		return toolError("start the query with SELECT, WITH or VALUES")
	}
	return nil
}

func (t tools) query(ctx context.Context, args queryArgs) (queryResult, error) {
	if err := validateQuery(args.SQL); err != nil {
		return queryResult{}, err
	}
	var r *db.QueryResult
	var next string
	var err error
	if args.Page || args.PageToken != "" {
		pager, initErr := t.pages()
		if initErr != nil {
			return queryResult{}, toolError("cannot initialize query paging")
		}
		r, next, err = pager.Read(ctx, args.SQL, args.Limit, args.PageToken)
		switch err {
		case db.ErrClickHousePaging, db.ErrPageShape, db.ErrPageSchema, db.ErrPageOrder, db.ErrPageToken:
			return queryResult{}, toolError(err.Error())
		}
		if err != nil {
			return queryResult{}, toolError("read-only query failed, check syntax, names and permissions").causedBy(err)
		}
	} else {
		r, err = t.pool.ReadQuery(ctx, args.SQL, args.Limit)
		if err != nil {
			return queryResult{}, errcode.Diagnose(err, args.SQL)
		}
	}
	// Reject large cells before the SDK copies and validates the JSON.
	remaining, tooLarge := t.policy.resultLimit(0)
	rows := make([][]*string, len(r.Rows))
	for i, row := range r.Rows {
		rows[i] = make([]*string, len(row))
		for j := range row {
			if !r.IsNull(i, j) {
				remaining -= int64(len(row[j]))
				if remaining < 0 {
					return queryResult{}, tooLarge
				}
				rows[i][j] = &row[j]
			}
		}
	}
	return queryResult{r.Columns, rows, len(rows), r.Truncated, next}, nil
}
