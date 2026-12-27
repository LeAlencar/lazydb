package db

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

type mysqlBackend struct {
	tunnel                 *sshtunnel.Tunnel
	pool                   *sql.DB
	driver, database, host string
	readOnly               bool
}

// Build the driver configuration directly. Passing URL query parameters through
// to the driver would also allow them to change session variables and file access.
func mysqlConfig(dsn string) (string, *mysql.Config, error) {
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "mysql" && u.Scheme != "mariadb") || u.Hostname() == "" ||
		u.User.Username() == "" || u.Fragment != "" {
		return "", nil, errors.New("expected mysql://user@host/database or mariadb://user@host/database")
	}
	database := strings.TrimPrefix(u.Path, "/")
	if database == "" || strings.ContainsAny(database, "/\x00") {
		return "", nil, errors.New("a MySQL or MariaDB database name is required")
	}
	port := u.Port()
	if port == "" {
		port = "3306"
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return "", nil, errors.New("invalid MySQL or MariaDB port")
	}
	params, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(params) > 1 || (len(params) == 1 && len(params["tls"]) != 1) {
		return "", nil, errors.New("only tls=true or tls=false is supported for MySQL and MariaDB")
	}
	cfg := mysql.NewConfig()
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(u.Hostname(), port)
	cfg.User = u.User.Username()
	cfg.Passwd, _ = u.User.Password()
	cfg.DBName = database
	cfg.TLSConfig = "true"
	if params.Has("tls") {
		cfg.TLSConfig = params.Get("tls")
		if cfg.TLSConfig != "true" && cfg.TLSConfig != "false" {
			return "", nil, errors.New("expected tls=true or tls=false")
		}
	}
	cfg.Logger = &mysql.NopLogger{}
	// Keep the default empty local file allowlist and single-statement protocol.
	return u.Scheme, cfg, nil
}

func openMySQL(ctx context.Context, dsn string, readOnly bool, tunnel *sshtunnel.Tunnel) (Backend, error) {
	driver, cfg, err := mysqlConfig(dsn)
	if err != nil {
		return nil, errcode.InvalidProfile.Wrap(err)
	}
	if tunnel != nil {
		cfg.DialFunc = tunnel.ForTarget(cfg.Addr).DialContext
	}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	pool := sql.OpenDB(connector)
	if err := pool.PingContext(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	host, _, _ := net.SplitHostPort(cfg.Addr)
	return &mysqlBackend{tunnel: tunnel, pool: pool, driver: driver, database: cfg.DBName, host: host, readOnly: readOnly}, nil
}

func (b *mysqlBackend) Close() {
	b.tunnel.Close()
	b.pool.Close()
}

func (b *mysqlBackend) Driver() string        { return b.driver }
func (b *mysqlBackend) Database() string      { return b.database }
func (b *mysqlBackend) Host() string          { return b.host }
func (b *mysqlBackend) DefaultSchema() string { return b.database }

func mysqlQuote(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

func mysqlTable(schema, table string) string {
	return mysqlQuote(schema) + "." + mysqlQuote(table)
}

func (b *mysqlBackend) CountRows(ctx context.Context, schema, table string) (int, error) {
	var count int
	err := b.pool.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+mysqlTable(schema, table)).Scan(&count)
	return count, err
}

func (b *mysqlBackend) TablePage(ctx context.Context, schema, table string, columns []ColumnInfo, size, page int) (*QueryResult, error) {
	return TableQuery{}.Page(ctx, b, schema, table, columns, size, page)
}

var mysqlReadStart = regexp.MustCompile(`(?i)^(?:select|with|show|desc|describe|explain|values|table)\b`)
var mysqlUnsafeRead = regexp.MustCompile(`(?i)\b(?:outfile|dumpfile)\b|/\*M?!`)

// Some MySQL commands commit the current transaction implicitly. Only admit
// read statements and reject server file exports and executable comments.
// The server transaction enforces read-only access even for CTEs.
func mysqlReadStatement(statement string) bool {
	if mysqlUnsafeRead.MatchString(statement) {
		return false
	}
	for {
		statement = strings.TrimSpace(statement)
		switch {
		case strings.HasPrefix(statement, "/*"):
			_, statement, _ = strings.Cut(statement[2:], "*/")
		case strings.HasPrefix(statement, "#") || (strings.HasPrefix(statement, "--") && len(statement) > 2 && statement[2] <= ' '):
			_, statement, _ = strings.Cut(statement, "\n")
		default:
			return mysqlReadStart.MatchString(statement)
		}
	}
}

func (b *mysqlBackend) ReadQuery(ctx context.Context, statement string, limit int) (*QueryResult, error) {
	return b.readQuery(ctx, statement, readOptions{limit: limit})
}

func (b *mysqlBackend) readQuery(ctx context.Context, statement string, out readOptions) (*QueryResult, error) {
	if !mysqlReadStatement(statement) {
		return nil, errcode.InvalidInput.New("expected one read-only MySQL or MariaDB query without file exports or executable comments")
	}
	tx, err := b.pool.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return out.sqlResult(ctx, tx, false, statement)
}

func (b *mysqlBackend) ExecuteQuery(ctx context.Context, statement string) (*QueryResult, error) {
	return b.ExecuteBatches(ctx, statement, nil)
}

func (b *mysqlBackend) ExecuteBatches(ctx context.Context, statement string, emit func(*QueryResult) error) (*QueryResult, error) {
	out := readOptions{limit: interactiveLimit, progress: emit}
	if b.readOnly {
		return b.readQuery(ctx, statement, out)
	}
	return out.sqlResult(ctx, b.pool, false, statement)
}
