package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

// Each connection, selection and query owns its pending work. A queued reply
// from a cancelled operation must never replace the current panel's contents.
type response struct {
	owner context.Context
	msg   tea.Msg
}

func request(owner context.Context, timeout time.Duration, fn func(context.Context) tea.Msg) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(owner, timeout)
		defer cancel()
		return response{owner, fn(ctx)}
	}
}

type connectionMsg struct {
	pool    db.Backend
	latency time.Duration
	err     error
}

func connectCmd(owner context.Context, dsn string) tea.Cmd {
	return request(owner, 15*time.Second, func(ctx context.Context) tea.Msg {
		start := time.Now()
		pool, err := db.Open(ctx, dsn, false)
		return connectionMsg{pool, time.Since(start), err}
	})
}

type schemasMsg struct {
	entries []sidebar.SchemaEntry
	err     error
}

func loadSchemasCmd(owner context.Context, pool db.Backend) tea.Cmd {
	return request(owner, 30*time.Second, func(ctx context.Context) tea.Msg {
		names, err := pool.ListSchemas(ctx)
		if err != nil {
			return schemasMsg{err: err}
		}
		tables, err := pool.ListTables(ctx, "")
		if err != nil {
			return schemasMsg{err: err}
		}
		bySchema := make(map[string][]db.TableInfo)
		for _, table := range tables {
			bySchema[table.Schema] = append(bySchema[table.Schema], table)
		}
		entries := make([]sidebar.SchemaEntry, 0, len(names))
		for _, s := range names {
			entries = append(entries, sidebar.SchemaEntry{Name: s, Tables: bySchema[s]})
		}
		return schemasMsg{entries: entries}
	})
}

type tableMsg struct {
	result  *db.QueryResult
	columns []db.ColumnInfo
	page    int
	err     error
}

func loadTableCmd(owner context.Context, pool db.Backend, schema, table string, page int) tea.Cmd {
	return request(owner, 30*time.Second, func(ctx context.Context) tea.Msg {
		var msg tableMsg
		msg.page = page
		msg.columns, msg.err = pool.DescribeTable(ctx, schema, table)
		if msg.err != nil {
			return msg
		}
		msg.result, msg.err = pool.TablePage(ctx, schema, table, msg.columns, tableview.PageSize, page)
		return msg
	})
}

// Index and relationship lookups must not hold up the first page. They
// belong to the selection and remain valid across changes of page.
type metadataMsg struct {
	indexes           []db.IndexInfo
	keys              []db.ForeignKey
	indexErr, linkErr error
}

func loadMetadataCmd(owner context.Context, pool db.Backend, schema, table string) tea.Cmd {
	return request(owner, 30*time.Second, func(ctx context.Context) tea.Msg {
		indexes, indexErr := pool.ListIndexes(ctx, schema, table)
		keys, linkErr := pool.ListForeignKeys(ctx, schema, table)
		return metadataMsg{indexes, keys, indexErr, linkErr}
	})
}

type totalRowsMsg struct {
	total int
	err   error
}

func countRowsCmd(owner context.Context, pool db.Backend, schema, table string) tea.Cmd {
	return request(owner, 30*time.Second, func(ctx context.Context) tea.Msg {
		count, err := pool.CountRows(ctx, schema, table)
		return totalRowsMsg{count, err}
	})
}

type queryMsg struct {
	result   *db.QueryResult
	query    string
	duration time.Duration
	err      error
}

func executeUserQueryCmd(owner context.Context, pool db.Backend, query string) tea.Cmd {
	return request(owner, 2*time.Minute, func(ctx context.Context) tea.Msg {
		start := time.Now()
		result, err := pool.ExecuteQuery(ctx, query)
		return queryMsg{result, query, time.Since(start), err}
	})
}
