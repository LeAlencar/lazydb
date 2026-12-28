package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/plan"
	"github.com/lealencar/lazydb/internal/rowdata"
	"github.com/lealencar/lazydb/internal/sshtunnel"
	"github.com/lealencar/lazydb/internal/tui"
	"github.com/spf13/pflag"
)

const (
	snapshotSQLBytes = 64 << 10
	watchMaxRows     = 1000
	watchMaxColumns  = 64
	watchMaxBytes    = 2 << 20
	watchCellBytes   = 16 << 10
)

func watchGuide() any {
	return map[string]any{
		"read_only": true, "terminal_only": true,
		"source":        "Read one query once from --file or piped stdin. Review it and press Enter to start.",
		"key":           "Repeat --key COLUMN for a unique, case-sensitive composite key. Uses diff equality and truncation rules.",
		"interval":      "Required --interval 1s to 1h, measured from completion. Each attempt has its own --timeout (up to 5m).",
		"controls":      "p pause or resume, arrows move, enter record, q or esc cancel",
		"default_limit": defaultLimit, "max_rows": watchMaxRows, "max_columns": watchMaxColumns,
		"max_label_bytes": rowdata.MaxLabelBytes, "max_sql_bytes": snapshotSQLBytes,
		"max_bytes": watchMaxBytes, "max_cell_bytes": watchCellBytes,
	}
}

func (o options) validateWatch(f *pflag.FlagSet) error {
	if f.NArg() != 1 || f.Changed("file") && o.file == "" || len(o.keys) == 0 {
		return errors.New("usage: lazydb watch --interval DURATION --key COLUMN [-f PATH] with SQL from a file or stdin")
	}
	if o.json || f.Changed("format") {
		return errors.New("watch uses a terminal view and takes no output format")
	}
	if o.interval < time.Second || o.interval > time.Hour {
		return errors.New("watch requires --interval between 1s and 1h")
	}
	if o.limit > watchMaxRows || o.timeout > 5*time.Minute {
		return fmt.Errorf("watch requires --limit up to %d and --timeout up to 5m", watchMaxRows)
	}
	for i, key := range o.keys {
		if i >= watchMaxColumns || strings.TrimSpace(key) == "" || len(key) > rowdata.MaxLabelBytes || slices.Contains(o.keys[:i], key) {
			return errors.New("watch requires distinct, nonempty --key columns within the column and label limits")
		}
	}
	return nil
}

func readSnapshotSQL(command, path string, in io.Reader) (string, error) {
	if path != "" && path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return "", fmt.Errorf("cannot open %s SQL file", command)
		}
		defer f.Close()
		in = f
	} else if in == nil || isTerminal(in) {
		return "", fmt.Errorf("pipe SQL to %s or supply --file PATH", command)
	}
	b, err := io.ReadAll(io.LimitReader(in, snapshotSQLBytes+1))
	if err != nil {
		return "", fmt.Errorf("cannot read %s SQL", command)
	}
	if len(b) > snapshotSQLBytes {
		return "", fmt.Errorf("%s SQL exceeds 64 KiB", command)
	}
	sql := strings.TrimPrefix(string(b), "\ufeff")
	if !utf8.ValidString(sql) || strings.ContainsRune(sql, 0) || strings.TrimSpace(sql) == "" {
		return "", fmt.Errorf("expected non-empty UTF-8 %s SQL without NUL bytes", command)
	}
	return sql, nil
}

func queryForDSN(sql, dsn string) bool {
	// The plan scanner distinguishes PostgreSQL quoting (including libpq
	// connection strings) from the common SELECT syntax used by other drivers.
	driver, _, _ := strings.Cut(dsn, ":")
	switch strings.ToLower(driver) {
	case "sqlite", "demo", "mysql", "mariadb", "clickhouse", "sqlserver", "oracle":
	default:
		driver = "postgres"
	}
	return plan.IsQuery(sql, driver)
}

func (o options) watchSource(sql string, ssh *sshtunnel.Config) *watchSource {
	return &watchSource{sql: sql, limit: o.limit, ssh: ssh != nil, open: func(ctx context.Context) (db.Backend, error) {
		dsn := o.dsn
		if o.watchProfile != nil {
			resolved, err := o.watchProfile.ResolveDSNContext(ctx)
			if err != nil {
				return nil, err
			}
			if !queryForDSN(sql, resolved) {
				return nil, errors.New("expected one read-only watch query")
			}
			dsn = resolved
		}
		pool, err := db.OpenWithSSH(ctx, dsn, true, ssh)
		if o.watchProfile != nil && err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errors.New("cannot open saved database connection")
		}
		return pool, err
	}}
}

func (p printer) watch(ctx context.Context, in io.Reader, sql string, o options, ssh *sshtunnel.Config) int {
	// With a secret reference the SQL dialect is unknown until the user
	// approves the first read. Check the actual dialect on every open.
	if !queryForDSN(sql, o.dsn) && (o.watchProfile == nil || !plan.IsQuery(sql, "mysql")) {
		return report(p.err, false, 2, errors.New("watch requires one read-only SELECT or VALUES query, optionally with WITH"))
	}
	src := o.watchSource(sql, ssh)
	session, cancel := context.WithCancel(ctx)
	defer src.close()
	defer cancel()
	m := tui.NewWatch(session, sql, o.keys, o.interval, o.timeout, src.read)
	return p.browseTerminal(session, in, "watch", m)
}

// Reuse the pool between successful reads. A failed connection (including an
// SSH transport) is discarded so the next attempt can reconnect. Bubble Tea
// can return before a command finishes, so cleanup waits for the active read.
type watchSource struct {
	sql   string
	limit int
	ssh   bool
	open  func(context.Context) (db.Backend, error)
	mu    sync.Mutex
	pool  db.Backend
}

func (s *watchSource) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pool != nil {
		s.pool.Close()
		s.pool = nil
	}
}

func (s *watchSource) read(ctx context.Context) (*db.QueryResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.pool == nil {
		pool, err := s.open(ctx)
		if err != nil {
			return nil, err
		}
		s.pool = pool
	}
	closePool := sync.OnceFunc(s.pool.Close)
	stop := func() bool { return true }
	if s.ssh {
		// Closing the tunnel also interrupts stalled driver I/O.
		stop = context.AfterFunc(ctx, closePool)
	}
	var result db.QueryResult
	remaining := watchMaxBytes
	truncated, err := db.StreamRead(ctx, s.pool, s.sql, s.limit, func(batch *db.QueryResult) error {
		if result.Columns == nil {
			if len(batch.Columns) > watchMaxColumns {
				return tui.ErrWatchSize
			}
			for _, name := range batch.Columns {
				if len(name) > rowdata.MaxLabelBytes {
					return tui.ErrWatchSize
				}
				remaining -= len(name)
			}
			result.Columns = batch.Columns
		}
		for _, row := range batch.Rows {
			for _, v := range row {
				remaining -= len(v)
				if remaining < 0 || len(v) > watchCellBytes {
					return tui.ErrWatchSize
				}
			}
		}
		result.AppendBatch(batch)
		return nil
	})
	if !stop() || err != nil || ctx.Err() != nil {
		closePool()
		s.pool = nil
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	result.Truncated = truncated
	return &result, nil
}
