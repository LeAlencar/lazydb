package tui

import (
	"context"
	"errors"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/plan"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
)

var errSQLRerun = errors.New("read-only rerun failed, check the original query and permissions")

// A result belongs to one connection and tab, even when several tabs have
// the same label. Result history retains submitted SQL, never bind values.
type sqlRerun struct {
	session  context.Context
	target   reportTarget
	sql      string
	columns  []string
	progress chan int
}

func (m Model) resultRerun(data *db.QueryResult) (*sqlRerun, string) {
	if m.pool == nil || data == nil {
		return nil, "Connection unavailable"
	}
	sql, driver := m.queryeditor.ResultSQL(), m.pool.Driver()
	if driver == "duckdb" {
		return nil, "DuckDB requires a row limit"
	}
	if !plan.IsQuery(sql, driver) || queryeditor.HasTemplateMarker(sql, driver) {
		return nil, "Needs a parameterless read"
	}
	return &sqlRerun{
		session: m.session, target: m.reportTarget(), sql: sql,
		columns: slices.Clone(data.Columns),
	}, ""
}

func (r *sqlRerun) matches(m *Model, data *db.QueryResult) bool {
	return r.session == m.session && r.session.Err() == nil && r.target == m.reportTarget() &&
		data == m.queryeditor.Results() && r.sql == m.queryeditor.ResultSQL() &&
		slices.Equal(r.columns, data.Columns)
}

// Stream runs only through the read-only driver path. Keep writer errors
// (including a header mismatch), but never display driver diagnostics that
// might include returned data. Progress counts only flushed batches.
func (r sqlRerun) Stream(ctx context.Context, consume func(*db.QueryResult) error) error {
	var writeErr error
	var last time.Time
	rows := 0
	truncated, err := db.StreamRead(ctx, r.target.pool, r.sql, 0, func(batch *db.QueryResult) error {
		if writeErr = consume(batch); writeErr != nil {
			return writeErr
		}
		rows += len(batch.Rows)
		if time.Since(last) >= 100*time.Millisecond {
			select {
			case r.progress <- rows:
				last = time.Now()
			default: // A slow terminal must never hold up the cursor.
			}
		}
		return nil
	})
	switch {
	case writeErr != nil:
		return writeErr
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil || truncated:
		return errSQLRerun
	}
	return nil
}

func (r sqlRerun) progressLines(rows int) []string {
	return []string{"Rerunning read-only SQL…", db.RowCountLabel(rows) + " written", r.target.label}
}

// The writer cancels ctx on every exit. Late counts are dropped by the
// response router, while the final receipt uses the longer-lived tab session.
func (r sqlRerun) nextProgress(ctx context.Context, d *dialog) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-ctx.Done():
			return nil
		case rows := <-r.progress:
			return response{ctx, dialogResult{owner: d, lines: r.progressLines(rows), next: r.nextProgress(ctx, d)}}
		}
	}
}
