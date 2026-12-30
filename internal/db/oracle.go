package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/sshtunnel"
	go_ora "github.com/sijms/go-ora/v2"
	"github.com/sijms/go-ora/v2/network"
)

type oracleBackend struct {
	tunnel                *sshtunnel.Tunnel
	pool                  *sql.DB
	host, service, schema string
	readOnly              bool
}

var errOracleURL = errors.New("expected oracle://user:password@host:1521/service without URL options")

func oracleURL(dsn string) (*url.URL, error) {
	// go-ora also accepts local file paths and connection descriptors as options.
	// Only forward the credentials, host, port and service from the URL.
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme != "oracle" || u.Hostname() == "" || u.User.Username() == "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errOracleURL
	}
	password, _ := u.User.Password()
	service := strings.TrimPrefix(u.Path, "/")
	if password == "" || service == "" || strings.ContainsAny(service, "/()= \t\n\r\x00") ||
		strings.ContainsAny(u.Hostname(), "()=\x00") {
		return nil, errOracleURL
	}
	port := u.Port()
	if port == "" {
		port = "1521"
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return nil, errOracleURL
	}
	u.Host = net.JoinHostPort(u.Hostname(), port)
	return u, nil
}

func openOracle(ctx context.Context, dsn string, readOnly bool, tunnel *sshtunnel.Tunnel) (Backend, error) {
	u, err := oracleURL(dsn)
	if err != nil {
		return nil, errcode.InvalidProfile.Wrap(err)
	}
	// With the default of 25, go-ora recalculates the fetch size after the
	// first batch. Narrow projections with an untyped NULL can then fail
	// with ORA-03146. Use a fixed fetch size, including for streamed reports.
	u.RawQuery = "PREFETCH_ROWS=64"
	connector := go_ora.NewConnector(u.String())
	if tunnel != nil {
		connector.(*go_ora.OracleConnector).Dialer(tunnel.ForTarget(u.Host))
	}
	b := &oracleBackend{
		tunnel: tunnel, pool: sql.OpenDB(connector),
		host: u.Hostname(), service: strings.TrimPrefix(u.Path, "/"), readOnly: readOnly,
	}
	// The server resolves the actual case of quoted and unquoted user names.
	if err := b.pool.QueryRowContext(ctx, "SELECT SYS_CONTEXT('USERENV', 'SESSION_USER') FROM SYS.DUAL").Scan(&b.schema); err != nil {
		b.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Driver errors can include the connection string. Retain only an ORA code.
		message := "Oracle connection failed"
		var ora *network.OracleError
		if errors.As(err, &ora) {
			message = fmt.Sprintf("Oracle connection failed (ORA-%05d)", ora.ErrCode)
		}
		return nil, errcode.Classify(err, errcode.ConnectionFailed).New(message)
	}
	return b, nil
}

func (b *oracleBackend) Close() {
	b.tunnel.Close()
	b.pool.Close()
}

func (b *oracleBackend) Driver() string        { return "oracle" }
func (b *oracleBackend) Database() string      { return b.service }
func (b *oracleBackend) Host() string          { return b.host }
func (b *oracleBackend) DefaultSchema() string { return b.schema }

// A connection targets one service. Other schemas are browsable in that service.
func (b *oracleBackend) ListDatabases(context.Context) ([]string, error) {
	return []string{b.service}, nil
}

func oracleQuote(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func oracleTable(schema, table string) string {
	return oracleQuote(schema) + "." + oracleQuote(table)
}

func (b *oracleBackend) CountRows(ctx context.Context, schema, table string) (int, error) {
	var count int
	err := b.pool.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+oracleTable(schema, table)).Scan(&count)
	return count, err
}

func (b *oracleBackend) TablePage(ctx context.Context, schema, table string, columns []ColumnInfo, size, page int) (*QueryResult, error) {
	return TableQuery{}.Page(ctx, b, schema, table, columns, size, page)
}

func (b *oracleBackend) ReadQuery(ctx context.Context, statement string, limit int) (*QueryResult, error) {
	return b.readQuery(ctx, statement, readOptions{limit: limit})
}

func (b *oracleBackend) readQuery(ctx context.Context, statement string, out readOptions) (result *QueryResult, err error) {
	statement, _, err = oracleStatement(statement, true)
	if err != nil {
		return nil, errcode.InvalidInput.Wrap(err)
	}
	if b.schema == "SYS" {
		return nil, errors.New("Oracle does not enforce read-only transactions for SYS")
	}
	// go-ora rejects sql.TxOptions.ReadOnly. Disable autocommit and make
	// SET TRANSACTION the first statement on this transaction's connection.
	conn, err := b.pool.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	// go-ora retains the BeginTx context for Rollback. A cancelled
	// context would send a second break while rolling back. BeginTx only
	// disables autocommit here. Both statements still use the caller's ctx.
	tx, err := conn.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		return nil, err
	}
	// Pin the session through rollback. A cancelled cursor can leave an
	// Oracle break pending even after Rollback returns. Streaming also
	// cancels the cursor on early termination, including a row limit.
	defer func() {
		rollbackErr := tx.Rollback()
		interrupted := out.consume != nil && (err != nil || result != nil && result.Truncated)
		if rollbackErr != nil || ctx.Err() != nil || interrupted {
			// Discard only this session. Never replay the statement.
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()
	if _, err := tx.ExecContext(ctx, "SET TRANSACTION READ ONLY"); err != nil {
		return nil, err
	}
	return out.sqlResult(ctx, tx, false, statement)
}

func (b *oracleBackend) ExecuteQuery(ctx context.Context, statement string) (*QueryResult, error) {
	return b.ExecuteBatches(ctx, statement, nil)
}

func (b *oracleBackend) ExecuteBatches(ctx context.Context, statement string, emit func(*QueryResult) error) (*QueryResult, error) {
	out := readOptions{limit: interactiveLimit, progress: emit}
	if b.readOnly {
		return b.readQuery(ctx, statement, out)
	}
	statement, verb, err := oracleStatement(statement, false)
	if err != nil {
		return nil, err
	}
	if verb == "SELECT" || verb == "WITH" {
		return out.sqlResult(ctx, b.pool, false, statement)
	}
	result, err := b.pool.ExecContext(ctx, statement)
	if err != nil {
		return nil, err
	}
	command := "Statement completed"
	switch verb {
	case "INSERT", "UPDATE", "DELETE", "MERGE":
		if n, err := result.RowsAffected(); err == nil {
			command = fmt.Sprintf("%s %d", verb, n)
		}
	}
	return &QueryResult{Columns: []string{}, Command: command}, nil
}
