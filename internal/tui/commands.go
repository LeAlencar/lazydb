package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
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
	cities  map[string]string
	result  *db.QueryResult
	columns []db.ColumnInfo
	view    tableview.Bookmark
	err     error
}

func loadTableCmd(owner context.Context, pool db.Backend, schema, table string, view tableview.Bookmark, demo bool) tea.Cmd {
	return request(owner, 30*time.Second, func(ctx context.Context) tea.Msg {
		var msg tableMsg
		msg.view = view
		msg.columns, msg.err = pool.DescribeTable(ctx, schema, table)
		if msg.err != nil {
			return msg
		}
		msg.result, msg.err = view.Query.BrowsePage(ctx, pool, schema, table, msg.columns, tableview.PageSize, view.Page, view.Cursor)
		if demo && table == "orders" && msg.err == nil && len(view.Query.Filters) == 0 {
			rows, err := pool.ReadQuery(ctx, "SELECT id, city FROM orders JOIN customers USING (customer_id)", tableview.PageSize)
			if err == nil {
				msg.cities = make(map[string]string, len(rows.Rows))
				for _, row := range rows.Rows {
					msg.cities[row[0]] = row[1]
				}
			}
		}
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

func countRowsCmd(owner context.Context, pool db.Backend, schema, table string, view db.TableQuery) tea.Cmd {
	return request(owner, 30*time.Second, func(ctx context.Context) tea.Msg {
		count, err := view.Count(ctx, pool, schema, table)
		return totalRowsMsg{count, err}
	})
}

type queryMsg struct {
	batch    render.Grid
	next     tea.Cmd
	query    string
	duration time.Duration
	err      error
}

func executeUserQueryCmd(owner context.Context, pool db.Backend, query string) tea.Cmd {
	return func() tea.Msg {
		if owner.Err() != nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(owner, 2*time.Minute)
		start := time.Now()
		// A single reader owns the cursor. Each response schedules only the
		// next receive, so a slow terminal can't accumulate a queue of rows.
		updates := make(chan queryMsg)
		next := func() tea.Msg {
			select {
			case msg := <-updates:
				return response{owner, msg}
			case <-ctx.Done():
				return response{owner, queryMsg{query: query, duration: time.Since(start), err: ctx.Err()}}
			}
		}
		go func() {
			defer cancel()
			send := func(r *db.QueryResult, more tea.Cmd, err error) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				msg := queryMsg{batch: render.NewGrid(r), next: more, query: query, duration: time.Since(start), err: err}
				select {
				case updates <- msg:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			r, err := pool.ExecuteBatches(ctx, query, func(batch *db.QueryResult) error {
				return send(batch, next, nil)
			})
			send(r, nil, err)
		}()
		return next()
	}
}

type relatedMsg struct{ result *db.QueryResult }

type previewRequest struct {
	data   *db.QueryResult
	row    int
	key    string
	cancel context.CancelFunc
}

// Debounce cursor movement, and tie the reply to this exact selection. Even a
// driver that finishes after cancellation cannot replace a newer preview.
func (m *Model) syncPreview() tea.Cmd {
	if !m.relatedPreview {
		return nil
	}
	var data *db.QueryResult
	var row int
	var key db.ForeignKey
	var values []string
	if m.pool != nil && m.selection != nil && m.inspectorHeight() > 0 {
		key, values = m.tableview.Relation()
		if len(values) > 0 {
			g, _ := m.tableview.Record()
			data = g.Data
			row, _ = g.Cursor()
		}
	}
	p := &m.preview
	if p.data == data && p.row == row && p.key == key.Name {
		return nil
	}
	if p.cancel != nil {
		p.cancel()
	}
	m.tableview.SetRelated(nil)
	*p = previewRequest{data: data, row: row, key: key.Name}
	if data == nil {
		return nil
	}
	owner, cancel := context.WithCancel(m.selection)
	p.cancel = cancel
	pool := m.pool
	return request(owner, 4*time.Second, func(ctx context.Context) tea.Msg {
		select {
		case <-ctx.Done():
			return relatedMsg{}
		case <-time.After(120 * time.Millisecond):
		}
		// Retain the visible key mapping when the parent isn't accessible.
		result, _ := db.RelatedRow(ctx, pool, key, values)
		return relatedMsg{result}
	})
}
