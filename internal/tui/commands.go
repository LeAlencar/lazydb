package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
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
	pool    *pgxpool.Pool
	latency time.Duration
	err     error
}

func connectCmd(owner context.Context, dsn string) tea.Cmd {
	return request(owner, 15*time.Second, func(ctx context.Context) tea.Msg {
		start := time.Now()
		pool, err := db.Connect(ctx, dsn)
		return connectionMsg{pool, time.Since(start), err}
	})
}

type schemasMsg struct {
	entries []sidebar.SchemaEntry
	err     error
}

func loadSchemasCmd(owner context.Context, pool *pgxpool.Pool) tea.Cmd {
	return request(owner, 30*time.Second, func(ctx context.Context) tea.Msg {
		names, err := db.ListSchemas(ctx, pool)
		if err != nil {
			return schemasMsg{err: err}
		}
		tables, err := db.ListTables(ctx, pool, "")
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
	indexes []db.IndexInfo
	page    int
	err     error
}

func loadTableCmd(owner context.Context, pool *pgxpool.Pool, schema, table string, page int) tea.Cmd {
	return request(owner, 30*time.Second, func(ctx context.Context) tea.Msg {
		var msg tableMsg
		msg.page = page
		msg.columns, msg.err = db.DescribeTable(ctx, pool, schema, table)
		if msg.err != nil {
			return msg
		}
		msg.indexes, msg.err = db.ListIndexes(ctx, pool, schema, table)
		if msg.err != nil {
			return msg
		}
		msg.result, msg.err = db.TablePage(ctx, pool, pgx.Identifier{schema, table}, msg.columns, tableview.PageSize, page)
		return msg
	})
}

type totalRowsMsg struct {
	total int
	err   error
}

func countRowsCmd(owner context.Context, pool *pgxpool.Pool, schema, table string) tea.Cmd {
	return request(owner, 30*time.Second, func(ctx context.Context) tea.Msg {
		count, err := db.CountRows(ctx, pool, schema, table)
		return totalRowsMsg{count, err}
	})
}

type queryMsg struct {
	result   *db.QueryResult
	query    string
	duration time.Duration
	err      error
}

func executeUserQueryCmd(owner context.Context, pool *pgxpool.Pool, query string) tea.Cmd {
	return request(owner, 2*time.Minute, func(ctx context.Context) tea.Msg {
		start := time.Now()
		result, err := db.ExecuteQuery(ctx, pool, query)
		return queryMsg{result, query, time.Since(start), err}
	})
}
