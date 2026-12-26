package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	go_ora "github.com/sijms/go-ora/v2"
	"github.com/sijms/go-ora/v2/network"
)

type oracleBackend struct {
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

func openOracle(ctx context.Context, dsn string, readOnly bool) (Backend, error) {
	u, err := oracleURL(dsn)
	if err != nil {
		return nil, err
	}
	b := &oracleBackend{
		pool: sql.OpenDB(go_ora.NewConnector(u.String())),
		host: u.Hostname(), service: strings.TrimPrefix(u.Path, "/"), readOnly: readOnly,
	}
	// The server resolves the actual case of quoted and unquoted user names.
	if err := b.pool.QueryRowContext(ctx, "SELECT SYS_CONTEXT('USERENV', 'SESSION_USER') FROM SYS.DUAL").Scan(&b.schema); err != nil {
		b.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Driver errors can include the connection string. Retain only an ORA code.
		var ora *network.OracleError
		if errors.As(err, &ora) {
			return nil, fmt.Errorf("Oracle connection failed (ORA-%05d)", ora.ErrCode)
		}
		return nil, errors.New("Oracle connection failed")
	}
	return b, nil
}

func (b *oracleBackend) Close()                { b.pool.Close() }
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
	var keys []string
	for _, col := range columns {
		if col.IsPrimary {
			keys = append(keys, oracleQuote(col.Name))
		}
	}
	if len(keys) == 0 {
		keys = append(keys, "ROWID")
	}
	pageQuery := func(order []string) (*QueryResult, error) {
		statement := fmt.Sprintf("SELECT * FROM %s ORDER BY %s OFFSET %d ROWS FETCH NEXT %d ROWS ONLY",
			oracleTable(schema, table), strings.Join(order, ", "), page*size, size)
		return sqlResult(ctx, b.pool, statement, size)
	}
	result, err := pageQuery(keys)
	// A join or aggregate view need not expose a ROWID. In that case order
	// by all comparable columns, omitting types Oracle cannot sort.
	var ora *network.OracleError
	if errors.As(err, &ora) && (ora.ErrCode == 1445 || ora.ErrCode == 1446) {
		var order []string
		for _, col := range columns {
			switch col.DataType {
			case "BLOB", "CLOB", "NCLOB", "BFILE", "LONG", "LONG RAW", "XMLTYPE", "JSON":
				continue
			}
			order = append(order, oracleQuote(col.Name))
		}
		if len(order) > 0 {
			return pageQuery(order)
		}
	}
	return result, err
}

func (b *oracleBackend) ReadQuery(ctx context.Context, statement string, limit int) (*QueryResult, error) {
	statement, _, err := oracleStatement(statement, true)
	if err != nil {
		return nil, err
	}
	if b.schema == "SYS" {
		return nil, errors.New("Oracle does not enforce read-only transactions for SYS")
	}
	// go-ora rejects sql.TxOptions.ReadOnly. Disable autocommit and make
	// SET TRANSACTION the first statement on this transaction's connection.
	tx, err := b.pool.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "SET TRANSACTION READ ONLY"); err != nil {
		return nil, err
	}
	return sqlResult(ctx, tx, statement, limit)
}

func (b *oracleBackend) ExecuteQuery(ctx context.Context, statement string) (*QueryResult, error) {
	if b.readOnly {
		return b.ReadQuery(ctx, statement, 1000)
	}
	statement, verb, err := oracleStatement(statement, false)
	if err != nil {
		return nil, err
	}
	if verb == "SELECT" || verb == "WITH" {
		return sqlResult(ctx, b.pool, statement, 1000)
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
