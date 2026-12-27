package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/lealencar/lazydb/internal/errcode"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

type sqliteBackend struct {
	db       *sql.DB
	path     string
	readOnly bool
}

// SQLite DSNs are file paths, never raw driver options. Build our own URI so
// opening a profile cannot create a missing database or run caller-supplied PRAGMAs.
func openSQLite(ctx context.Context, dsn string, readOnly bool) (Backend, error) {
	scheme, encoded, ok := strings.Cut(dsn, ":")
	if !ok || !strings.EqualFold(scheme, "sqlite") || strings.ContainsAny(encoded, "?#") {
		return nil, errcode.InvalidProfile.New("expected sqlite:PATH with URL-escaped file name and no options")
	}
	path, err := url.PathUnescape(strings.TrimPrefix(encoded, "//"))
	if err != nil || path == "" || strings.ContainsRune(path, 0) {
		return nil, errcode.InvalidProfile.New("invalid SQLite file path")
	}
	// Accept both /C:/path and C:/path on Windows.
	if strings.HasPrefix(path, "/") && filepath.VolumeName(path[1:]) != "" {
		path = path[1:]
	}
	db, err := openSQLiteFile(ctx, path, readOnly)
	if err != nil {
		return nil, err
	}
	return db, nil
}

func openSQLiteFile(ctx context.Context, path string, readOnly bool) (*sqliteBackend, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		// Avoid echoing a malformed URL (which may include credentials).
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			err = pathErr.Err
		}
		return nil, errcode.Classify(err, errcode.InvalidProfile).Wrap(fmt.Errorf("cannot open SQLite file: %w", err))
	}
	if !info.Mode().IsRegular() {
		return nil, errcode.InvalidProfile.New("expected a regular SQLite database file")
	}
	options := url.Values{"mode": {"rw"}, "_pragma": {"foreign_keys(1)"}}
	if readOnly {
		options.Set("mode", "ro")
		options.Add("_pragma", "query_only(1)")
	}
	name := filepath.ToSlash(path)
	if !strings.HasPrefix(name, "/") {
		name = "/" + name
	}
	uri := url.URL{Scheme: "file", Path: name, RawQuery: options.Encode()}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	// Keep PRAGMAs, temporary tables and attached databases in the same session.
	db.SetMaxOpenConns(1)
	// Ping alone does not detect text files or malformed database headers.
	var version int
	if err = db.QueryRowContext(ctx, "PRAGMA schema_version").Scan(&version); err != nil {
		db.Close()
		return nil, err
	}
	return &sqliteBackend{db: db, path: path, readOnly: readOnly}, nil
}

func (s *sqliteBackend) Close()                { s.db.Close() }
func (s *sqliteBackend) Driver() string        { return "sqlite" }
func (s *sqliteBackend) Database() string      { return filepath.Base(s.path) }
func (s *sqliteBackend) Host() string          { return "local" }
func (s *sqliteBackend) DefaultSchema() string { return "main" }

func (s *sqliteBackend) ListDatabases(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT name FROM pragma_database_list ORDER BY seq")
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

func (s *sqliteBackend) ListSchemas(ctx context.Context) ([]string, error) {
	return s.ListDatabases(ctx)
}

func (s *sqliteBackend) ListTables(ctx context.Context, schema string) ([]TableInfo, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT schema, name, type='view'
		FROM pragma_table_list
		WHERE (?1='' OR schema=?1 COLLATE NOCASE)
		  AND type IN ('table','view','virtual') AND substr(name,1,7)<>'sqlite_'
		ORDER BY schema, name`, schema)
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

func (s *sqliteBackend) DescribeTable(ctx context.Context, schema, table string) ([]ColumnInfo, error) {
	// An INTEGER PRIMARY KEY rowid alias never contains NULL. Other primary
	// keys on ordinary SQLite tables may allow NULL unless explicitly constrained.
	rows, err := s.db.QueryContext(ctx, `
		SELECT name, type, "notnull"=0 AND NOT (
			pk=1 AND upper(type)='INTEGER' AND NOT EXISTS (
				SELECT 1 FROM pragma_index_list(?1,?2) WHERE origin='pk'
			)), COALESCE(dflt_value,''), pk>0
		FROM pragma_table_xinfo(?1,?2)
		WHERE hidden<>1 ORDER BY cid`, table, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := []ColumnInfo{}
	for rows.Next() {
		var c ColumnInfo
		if err := rows.Scan(&c.Name, &c.DataType, &c.IsNullable, &c.Default, &c.IsPrimary); err != nil {
			return nil, err
		}
		cols = append(cols, c)
	}
	return cols, rows.Err()
}

func (s *sqliteBackend) ListIndexes(ctx context.Context, schema, table string) ([]IndexInfo, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT i.name, i."unique", COALESCE(c.name, '(expression)')
		FROM pragma_index_list(?1,?2) i
		JOIN pragma_index_info(i.name,?2) c
		ORDER BY i.name, c.seqno`, table, schema)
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

func (s *sqliteBackend) ListForeignKeys(ctx context.Context, schema, table string) ([]ForeignKey, error) {
	// For REFERENCES parent with no explicit columns, SQLite reports NULL
	// targets. Resolve them by position in the parent's primary key.
	rows, err := s.db.QueryContext(ctx, `
		SELECT f.id, f."table", f."from", COALESCE(f."to", p.name, '')
		FROM pragma_foreign_key_list(?1,?2) f
		LEFT JOIN pragma_table_xinfo(f."table",?2) p
		  ON f."to" IS NULL AND p.pk=f.seq+1
		ORDER BY f.id, f.seq`, table, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []ForeignKey{}
	last := -1
	for rows.Next() {
		var id int
		var target, from, to string
		if err := rows.Scan(&id, &target, &from, &to); err != nil {
			return nil, err
		}
		if id != last {
			// SQLite exposes a per-table constraint ID but no constraint name.
			keys = append(keys, ForeignKey{Name: fmt.Sprintf("fk_%d", id), Schema: schema, Table: target})
			last = id
		}
		k := &keys[len(keys)-1]
		k.Columns = append(k.Columns, from)
		k.References = append(k.References, to)
	}
	return keys, rows.Err()
}

func sqliteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func (s *sqliteBackend) CountRows(ctx context.Context, schema, table string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM "+sqliteIdent(schema)+"."+sqliteIdent(table)).Scan(&n)
	return n, err
}

func (s *sqliteBackend) TablePage(ctx context.Context, schema, table string, cols []ColumnInfo, size, page int) (*QueryResult, error) {
	return TableQuery{}.Page(ctx, s, schema, table, cols, size, page)
}

func (s *sqliteBackend) ReadQuery(ctx context.Context, statement string, limit int) (*QueryResult, error) {
	return s.readQuery(ctx, statement, readOptions{limit: limit})
}

func (s *sqliteBackend) readQuery(ctx context.Context, statement string, out readOptions) (*QueryResult, error) {
	if err := checkSQLiteStatement(statement, true); err != nil {
		return nil, errcode.InvalidInput.Wrap(err)
	}
	if !s.readOnly {
		reader, err := openSQLiteFile(ctx, s.path, true)
		if err != nil {
			return nil, err
		}
		defer reader.Close()
		s = reader
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if _, err = sqlite.Limit(conn, sqlite3.SQLITE_LIMIT_ATTACHED, 0); err != nil {
		return nil, err
	}
	return out.sqlResult(ctx, conn, true, statement)
}

func (s *sqliteBackend) ExecuteQuery(ctx context.Context, statement string) (*QueryResult, error) {
	return s.ExecuteBatches(ctx, statement, nil)
}

func (s *sqliteBackend) ExecuteBatches(ctx context.Context, statement string, emit func(*QueryResult) error) (*QueryResult, error) {
	out := readOptions{limit: interactiveLimit, progress: emit}
	if s.readOnly {
		return s.readQuery(ctx, statement, out)
	}
	if err := checkSQLiteStatement(statement, false); err != nil {
		return nil, err
	}
	return out.sqlResult(ctx, s.db, true, statement)
}
