package db

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/sshtunnel"
	mssql "github.com/microsoft/go-mssqldb"
	"github.com/microsoft/go-mssqldb/msdsn"
)

type sqlServer struct {
	tunnel                 *sshtunnel.Tunnel
	db                     *sql.DB
	host, database, schema string
	readOnly               bool
}

var errSQLServerURL = errors.New("invalid SQL Server URL, expected sqlserver://user:password@host:port/database")

// The driver interprets URL paths as instance names. lazydb uses them as
// database names, matching its other URL-based drivers.
func sqlServerConfig(dsn string) (msdsn.Config, error) {
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme != "sqlserver" || u.Hostname() == "" || u.Fragment != "" {
		return msdsn.Config{}, errSQLServerURL
	}
	if u.Port() == "" {
		u.Host = net.JoinHostPort(u.Hostname(), "1433")
	}
	options, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return msdsn.Config{}, errSQLServerURL
	}
	params := url.Values{}
	for k, values := range options {
		k = strings.ToLower(k)
		switch k {
		case msdsn.Database, msdsn.Encrypt, msdsn.TrustServerCertificate, msdsn.HostNameInCertificate, msdsn.Certificate:
		default:
			return msdsn.Config{}, errors.New("unsupported SQL Server URL parameter")
		}
		if len(values) != 1 || params.Has(k) || values[0] == "" {
			return msdsn.Config{}, errSQLServerURL
		}
		params.Set(k, values[0])
	}
	if database := strings.TrimPrefix(u.Path, "/"); database != "" {
		if params.Has(msdsn.Database) {
			return msdsn.Config{}, errSQLServerURL
		}
		params.Set(msdsn.Database, database)
	}
	if !params.Has(msdsn.Encrypt) {
		params.Set(msdsn.Encrypt, "true")
	}
	u.Path, u.RawPath, u.RawQuery = "", "", params.Encode()
	cfg, err := msdsn.Parse(u.String())
	if err != nil || cfg.Port == 0 {
		return msdsn.Config{}, errSQLServerURL
	}
	cfg.AppName = "lazydb"
	cfg.Encoding.GuidConversion = true
	return cfg, nil
}

func openSQLServer(ctx context.Context, dsn string, readOnly bool, tunnel *sshtunnel.Tunnel) (Backend, error) {
	cfg, err := sqlServerConfig(dsn)
	if err != nil {
		return nil, errcode.InvalidProfile.Wrap(err)
	}
	if tunnel != nil {
		cfg.Protocols = []string{"tcp"}
	}
	connector := mssql.NewConnectorConfig(cfg)
	if tunnel != nil {
		connector.Dialer = tunnel.ForTarget(net.JoinHostPort(cfg.Host, strconv.FormatUint(cfg.Port, 10)))
	}
	s := &sqlServer{tunnel: tunnel, db: sql.OpenDB(connector), host: cfg.Host, readOnly: readOnly}
	if err := s.db.QueryRowContext(ctx, "SELECT DB_NAME(), COALESCE(SCHEMA_NAME(), N'dbo')").Scan(&s.database, &s.schema); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *sqlServer) Close() {
	s.tunnel.Close()
	s.db.Close()
}

func (s *sqlServer) Driver() string        { return "sqlserver" }
func (s *sqlServer) Database() string      { return s.database }
func (s *sqlServer) Host() string          { return s.host }
func (s *sqlServer) DefaultSchema() string { return s.schema }

func (s *sqlServer) names(ctx context.Context, statement string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, statement)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func (s *sqlServer) ListDatabases(ctx context.Context) ([]string, error) {
	return s.names(ctx, `SELECT name FROM sys.databases WHERE state = 0 AND HAS_DBACCESS(name) = 1 ORDER BY name`)
}

func (s *sqlServer) ListSchemas(ctx context.Context) ([]string, error) {
	return s.names(ctx, `
		SELECT s.name FROM sys.schemas s
		WHERE s.name NOT IN ('sys', 'INFORMATION_SCHEMA', 'guest')
		  AND NOT EXISTS (SELECT 1 FROM sys.database_principals p
		                  WHERE p.is_fixed_role=1 AND p.name=s.name)
		ORDER BY s.name`)
}

func (s *sqlServer) ListTables(ctx context.Context, schema string) ([]TableInfo, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.name, o.name, CAST(CASE WHEN o.type='V' THEN 1 ELSE 0 END AS bit)
		FROM sys.objects o JOIN sys.schemas s ON s.schema_id=o.schema_id
		WHERE o.type IN ('U','V') AND o.is_ms_shipped=0 AND (@p1='' OR s.name=@p1)
		ORDER BY s.name, o.name`, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tables := []TableInfo{}
	for rows.Next() {
		var t TableInfo
		if err := rows.Scan(&t.Schema, &t.Name, &t.IsView); err != nil {
			return nil, err
		}
		tables = append(tables, t)
	}
	return tables, rows.Err()
}

func (s *sqlServer) DescribeTable(ctx context.Context, schema, table string) ([]ColumnInfo, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.name, t.name + CASE
			WHEN t.name IN ('nvarchar','nchar','varchar','char','binary','varbinary') THEN
				'(' + CASE WHEN c.max_length = -1 THEN 'max'
					WHEN t.name IN ('nvarchar','nchar') THEN CONVERT(varchar(5), c.max_length/2)
					ELSE CONVERT(varchar(5), c.max_length) END + ')'
			WHEN t.name IN ('decimal','numeric') THEN
				CONCAT('(', c.precision, ',', c.scale, ')')
			WHEN t.name IN ('time','datetime2','datetimeoffset') THEN CONCAT('(', c.scale, ')')
			ELSE '' END, c.is_nullable, COALESCE(OBJECT_DEFINITION(c.default_object_id), ''),
			CAST(CASE WHEN EXISTS (
				SELECT 1 FROM sys.indexes i JOIN sys.index_columns ic
					ON i.object_id=ic.object_id AND i.index_id=ic.index_id
				WHERE i.object_id=c.object_id AND ic.column_id=c.column_id AND i.is_primary_key=1
			) THEN 1 ELSE 0 END AS bit)
		FROM sys.columns c JOIN sys.types t ON t.user_type_id=c.user_type_id
		JOIN sys.objects o ON o.object_id=c.object_id
		JOIN sys.schemas s ON s.schema_id=o.schema_id
		WHERE s.name=@p1 AND o.name=@p2 AND o.type IN ('U','V') AND c.is_hidden=0
		ORDER BY c.column_id`, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns := []ColumnInfo{}
	for rows.Next() {
		var c ColumnInfo
		if err := rows.Scan(&c.Name, &c.DataType, &c.IsNullable, &c.Default, &c.IsPrimary); err != nil {
			return nil, err
		}
		columns = append(columns, c)
	}
	return columns, rows.Err()
}

func (s *sqlServer) ListIndexes(ctx context.Context, schema, table string) ([]IndexInfo, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT i.name, i.is_unique, c.name
		FROM sys.indexes i JOIN sys.index_columns ic ON ic.object_id=i.object_id AND ic.index_id=i.index_id
		JOIN sys.columns c ON c.object_id=ic.object_id AND c.column_id=ic.column_id
		JOIN sys.objects o ON o.object_id=i.object_id
		JOIN sys.schemas s ON s.schema_id=o.schema_id
		WHERE s.name=@p1 AND o.name=@p2 AND i.index_id>0 AND i.is_hypothetical=0
		ORDER BY i.name, ic.is_included_column, ic.key_ordinal, ic.index_column_id`, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	indexes := []IndexInfo{}
	for rows.Next() {
		var name, col string
		var unique bool
		if err := rows.Scan(&name, &unique, &col); err != nil {
			return nil, err
		}
		if len(indexes) == 0 || indexes[len(indexes)-1].Name != name {
			indexes = append(indexes, IndexInfo{Name: name, IsUnique: unique})
		}
		idx := &indexes[len(indexes)-1]
		idx.Columns = append(idx.Columns, col)
	}
	return indexes, rows.Err()
}

func (s *sqlServer) ListForeignKeys(ctx context.Context, schema, table string) ([]ForeignKey, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT fk.name, a.name, SCHEMA_NAME(rt.schema_id), rt.name, b.name
		FROM sys.foreign_keys fk
		JOIN sys.foreign_key_columns k ON fk.object_id=k.constraint_object_id
		JOIN sys.tables t ON k.parent_object_id=t.object_id
		JOIN sys.tables rt ON k.referenced_object_id=rt.object_id
		JOIN sys.columns a ON a.object_id=t.object_id AND a.column_id=k.parent_column_id
		JOIN sys.columns b ON b.object_id=rt.object_id AND b.column_id=k.referenced_column_id
		WHERE SCHEMA_NAME(t.schema_id)=@p1 AND t.name=@p2
		ORDER BY fk.name, k.constraint_column_id`, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []ForeignKey{}
	for rows.Next() {
		var key ForeignKey
		var col, ref string
		if err := rows.Scan(&key.Name, &col, &key.Schema, &key.Table, &ref); err != nil {
			return nil, err
		}
		if len(keys) == 0 || keys[len(keys)-1].Name != key.Name {
			keys = append(keys, key)
		}
		fk := &keys[len(keys)-1]
		fk.Columns = append(fk.Columns, col)
		fk.References = append(fk.References, ref)
	}
	return keys, rows.Err()
}

func sqlServerTable(schema, table string) string {
	q := mssql.TSQLQuoter{}
	return q.ID(schema) + "." + q.ID(table)
}

func (s *sqlServer) CountRows(ctx context.Context, schema, table string) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT_BIG(*) FROM "+sqlServerTable(schema, table)).Scan(&count)
	return count, err
}

func (s *sqlServer) TablePage(ctx context.Context, schema, table string, columns []ColumnInfo, size, page int) (*QueryResult, error) {
	return TableQuery{}.Page(ctx, s, schema, table, columns, size, page)
}

func (s *sqlServer) ExecuteQuery(ctx context.Context, statement string) (*QueryResult, error) {
	return s.ExecuteBatches(ctx, statement, nil)
}

func (s *sqlServer) ExecuteBatches(ctx context.Context, statement string, emit func(*QueryResult) error) (*QueryResult, error) {
	out := readOptions{limit: interactiveLimit, progress: emit}
	if s.readOnly {
		return s.readQuery(ctx, statement, out)
	}
	if _, err := sqlServerStatement(statement, false); err != nil {
		return nil, err
	}
	return out.sqlResult(ctx, s.db, false, statement)
}
