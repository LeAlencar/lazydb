package db

import (
	"context"
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

// Only an explicit cockroachdb URL selects this backend. Keep the pgx transport
// and result reader, but never dispatch PostgreSQL edit or plan operations.
type cockroachBackend struct{ *postgresBackend }

func (*cockroachBackend) Driver() string { return "cockroachdb" }

func cockroachConfig(dsn string) (*pgxpool.Config, error) {
	invalid := errcode.InvalidProfile.New("expected cockroachdb://user@host:26257/database with valid TLS settings")
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme != "cockroachdb" || u.User.Username() == "" || u.Hostname() == "" ||
		strings.Contains(u.Host, ",") || strings.HasSuffix(u.Host, ":") || strings.Contains(dsn, "#") ||
		len(u.Path) <= 1 || strings.HasPrefix(u.Path, "//") || strings.ContainsRune(u.Path, 0) {
		return nil, invalid
	}
	params, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, invalid
	}
	for key, values := range params {
		if len(values) != 1 {
			return nil, invalid
		}
		switch key {
		case "host", "hostaddr", "port", "service", "database", "dbname", "user", "password":
			return nil, invalid
		case "sslmode":
			switch values[0] {
			case "verify-full", "verify-ca", "require", "disable":
			default:
				return nil, invalid
			}
		}
	}
	if !params.Has("sslmode") {
		params.Set("sslmode", "verify-full")
	}
	u.Scheme, u.RawQuery = "postgres", params.Encode()
	if u.Port() == "" {
		u.Host = net.JoinHostPort(u.Hostname(), "26257")
	}
	cfg, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		return nil, invalid
	}
	// Cover generated catalog and browser reads as well as explicit transactions.
	cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		// A PostgreSQL server can answer a wire-level ping too.
		_, err := conn.Exec(ctx, "SHOW crdb_version")
		return err
	}
	return cfg, nil
}

func openCockroach(ctx context.Context, dsn string, tunnel *sshtunnel.Tunnel) (Backend, error) {
	cfg, err := cockroachConfig(dsn)
	if err != nil {
		return nil, err
	}
	pool, err := openPGPool(ctx, cfg, tunnel)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errcode.Classify(err, errcode.ConnectionFailed).New("cannot connect to CockroachDB, check the target, credentials and TLS settings")
	}
	return &cockroachBackend{&postgresBackend{Pool: pool, readOnly: true, tunnel: tunnel}}, nil
}

// Keep session, transaction and administrative commands out of the editor
// and reports too. The extended protocol enforces a single statement, and
// BEGIN READ ONLY protects against writes inside WITH.
var cockroachReadStart = regexp.MustCompile(`(?i)^\s*(SELECT|WITH|VALUES)\b`)

func (b *cockroachBackend) readQuery(ctx context.Context, sql string, out readOptions) (*QueryResult, error) {
	if !cockroachReadStart.MatchString(sql) || strings.ContainsRune(sql, 0) {
		return nil, errcode.InvalidInput.New("expected one read-only CockroachDB query starting with SELECT, WITH or VALUES")
	}
	result, err := b.postgresBackend.readQuery(ctx, sql, out)
	// CockroachDB uses invalid_prepared_statement_definition for multiple
	// statements in an extended-protocol Parse request.
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "42P14" {
		return nil, errcode.InvalidInput.Wrap(err)
	}
	return result, err
}

func (b *cockroachBackend) ReadQuery(ctx context.Context, sql string, limit int) (*QueryResult, error) {
	return b.readQuery(ctx, sql, readOptions{limit: limit})
}

func (b *cockroachBackend) ExecuteQuery(ctx context.Context, sql string) (*QueryResult, error) {
	return b.ExecuteBatches(ctx, sql, nil)
}

func (b *cockroachBackend) ExecuteBatches(ctx context.Context, sql string, emit func(*QueryResult) error) (*QueryResult, error) {
	return b.readQuery(ctx, sql, readOptions{limit: interactiveLimit, progress: emit})
}

func (b *cockroachBackend) TablePage(ctx context.Context, schema, table string, cols []ColumnInfo, size, page int) (*QueryResult, error) {
	return TableQuery{}.Page(ctx, b, schema, table, cols, size, page)
}
