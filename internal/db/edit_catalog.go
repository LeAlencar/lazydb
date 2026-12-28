package db

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
)

// DescribeTable omits generated/identity flags and some hidden columns. Read
// the complete key and edit restrictions on the transaction's own connection.
// Each query returns name, base type, primary, generated and nullable in order.
const sqliteEditCatalog = `
	SELECT name, type, pk > 0, hidden <> 0, "notnull" = 0 AND NOT (
		pk = 1 AND upper(type) = 'INTEGER' AND NOT EXISTS (
			SELECT 1 FROM pragma_index_list(?2, ?1) WHERE origin = 'pk'
		))
	FROM pragma_table_xinfo(?2, ?1)
	WHERE hidden <> 1 AND EXISTS (
		SELECT 1 FROM pragma_table_list WHERE schema = ?1 AND name = ?2
		AND type = 'table' AND substr(name, 1, 7) <> 'sqlite_'
	)
	ORDER BY cid`

const postgresEditCatalog = `
	SELECT a.attname, COALESCE(ty.typname, ''),
	       EXISTS (SELECT 1 FROM pg_catalog.pg_constraint pk WHERE pk.conrelid = t.oid
	               AND pk.contype = 'p' AND NOT pk.condeferrable AND a.attnum = ANY(pk.conkey)),
	       a.attidentity <> '' OR a.attgenerated <> '' OR
	           pg_catalog.pg_get_serial_sequence(t.oid::regclass::text, a.attname) IS NOT NULL,
	       NOT a.attnotnull
	FROM pg_catalog.pg_class t
	JOIN pg_catalog.pg_namespace n ON n.oid = t.relnamespace
	JOIN pg_catalog.pg_attribute a ON a.attrelid = t.oid
	LEFT JOIN pg_catalog.pg_type ty ON ty.oid = a.atttypid AND ty.typnamespace = 'pg_catalog'::regnamespace
	WHERE n.nspname = $1 AND t.relname = $2 AND a.attnum > 0 AND NOT a.attisdropped
	  AND (t.relkind = 'p' OR (t.relkind = 'r' AND NOT t.relhassubclass))
	ORDER BY a.attnum`

const mysqlEditCatalog = `
	SELECT c.COLUMN_NAME, c.DATA_TYPE, pk.COLUMN_NAME IS NOT NULL,
	       c.EXTRA LIKE '%auto_increment%' OR c.EXTRA LIKE '%VIRTUAL%'
	           OR c.EXTRA LIKE '%STORED%' OR c.EXTRA LIKE '%PERSISTENT%',
	       c.IS_NULLABLE = 'YES'
	FROM information_schema.COLUMNS c
	JOIN information_schema.TABLES t ON t.TABLE_SCHEMA = c.TABLE_SCHEMA AND t.TABLE_NAME = c.TABLE_NAME
	LEFT JOIN information_schema.KEY_COLUMN_USAGE pk
	       ON pk.TABLE_SCHEMA = c.TABLE_SCHEMA AND pk.TABLE_NAME = c.TABLE_NAME
	      AND pk.COLUMN_NAME = c.COLUMN_NAME AND pk.CONSTRAINT_NAME = 'PRIMARY'
	WHERE c.TABLE_SCHEMA = ? AND c.TABLE_NAME = ?
	  AND t.TABLE_TYPE = 'BASE TABLE' AND t.ENGINE = 'InnoDB'
	ORDER BY c.ORDINAL_POSITION`

const sqlServerEditCatalog = `
	SELECT c.name, CASE WHEN ty.is_user_defined = 0 THEN ty.name ELSE '' END,
	       CASE WHEN EXISTS (
	           SELECT 1 FROM sys.indexes i JOIN sys.index_columns ic
	             ON i.object_id = ic.object_id AND i.index_id = ic.index_id
	           WHERE i.object_id = c.object_id AND ic.column_id = c.column_id
	             AND i.is_primary_key = 1 AND i.is_disabled = 0 AND ic.key_ordinal > 0
	       ) THEN 1 ELSE 0 END,
	       CASE WHEN c.is_identity = 1 OR c.is_computed = 1 OR c.generated_always_type <> 0
	            THEN 1 ELSE 0 END, c.is_nullable
	FROM sys.tables t JOIN sys.schemas s ON s.schema_id = t.schema_id
	JOIN sys.columns c ON c.object_id = t.object_id
	JOIN sys.types ty ON ty.user_type_id = c.user_type_id
	WHERE s.name = @p1 AND t.name = @p2 AND t.is_ms_shipped = 0
	ORDER BY c.column_id`

const oracleEditCatalog = `
	SELECT c.COLUMN_NAME, c.DATA_TYPE,
	       CASE WHEN EXISTS (
	           SELECT 1 FROM SYS.ALL_CONSTRAINTS pk
	           JOIN SYS.ALL_CONS_COLUMNS k ON k.OWNER = pk.OWNER AND k.CONSTRAINT_NAME = pk.CONSTRAINT_NAME
	           WHERE pk.OWNER = c.OWNER AND pk.TABLE_NAME = c.TABLE_NAME AND k.COLUMN_NAME = c.COLUMN_NAME
	             AND pk.CONSTRAINT_TYPE = 'P' AND pk.STATUS = 'ENABLED' AND pk.VALIDATED = 'VALIDATED'
	             AND pk.DEFERRABLE = 'NOT DEFERRABLE'
	       ) THEN 1 ELSE 0 END,
	       CASE WHEN c.IDENTITY_COLUMN = 'YES' OR c.VIRTUAL_COLUMN = 'YES' THEN 1 ELSE 0 END,
	       CASE WHEN c.NULLABLE = 'Y' THEN 1 ELSE 0 END
	FROM SYS.ALL_TAB_COLS c JOIN SYS.ALL_TABLES t ON t.OWNER = c.OWNER AND t.TABLE_NAME = c.TABLE_NAME
	WHERE c.OWNER = :1 AND c.TABLE_NAME = :2 AND t.TEMPORARY = 'N'
	  AND (c.HIDDEN_COLUMN = 'NO' OR c.USER_GENERATED = 'YES')
	  AND NOT EXISTS (SELECT 1 FROM SYS.ALL_MVIEWS m WHERE m.OWNER = c.OWNER AND m.MVIEW_NAME = c.TABLE_NAME)
	ORDER BY c.COLUMN_ID`

type editColumn struct {
	name, typ                    string
	primary, generated, nullable bool
}

func (e editTx) checkMySQLTable(ctx context.Context, schema, table string) error {
	target := e.quote(schema) + "." + e.quote(table)
	// Acquire the table metadata lock before checking the storage engine.
	// A concurrent ALTER to a nontransactional engine must wait for us.
	if _, err := e.sqlTx.ExecContext(ctx, "SELECT 1 FROM "+target+" WHERE 1 = 0"); err != nil {
		return err
	}
	// A session-local TEMPORARY table can shadow the InnoDB table
	// reported by information_schema, even with a qualified name.
	var name, definition string
	if err := e.sqlTx.QueryRowContext(ctx, "SHOW CREATE TABLE "+target).Scan(&name, &definition); err != nil {
		return err
	}
	if !strings.HasPrefix(definition, "CREATE TABLE ") {
		return errors.New("editing requires a permanent base table")
	}
	return nil
}

func (e editTx) columns(ctx context.Context, schema, table string) ([]editColumn, error) {
	if e.driver == "mysql" || e.driver == "mariadb" {
		if err := e.checkMySQLTable(ctx, schema, table); err != nil {
			return nil, err
		}
	}
	return keyColumns(ctx, e.driver, e.pgTx, e.sqlTx, schema, table)
}

// Use the same checks for complete, enforced keys when paging and editing.
func keyColumns(ctx context.Context, driver string, pg querier, pool SQLQuerier, schema, table string) ([]editColumn, error) {
	var stmt string
	switch driver {
	case "postgres":
		stmt = postgresEditCatalog
	case "cockroachdb":
		stmt = cockroachPageCatalog
	case "sqlite":
		stmt = sqliteEditCatalog
	case "duckdb":
		stmt = duckPageColumns
	case "mysql", "mariadb":
		stmt = mysqlEditCatalog
	case "sqlserver":
		stmt = sqlServerEditCatalog
	case "oracle":
		stmt = oracleEditCatalog
	default:
		return nil, errors.New("cell editing unavailable for this driver")
	}
	var rows interface {
		Next() bool
		Scan(...any) error
		Err() error
	}
	if driver == "postgres" || driver == "cockroachdb" {
		r, err := pg.Query(ctx, stmt, pgx.QueryExecModeExec, schema, table)
		if err != nil {
			return nil, err
		}
		defer r.Close()
		rows = r
	} else {
		r, err := pool.QueryContext(ctx, stmt, schema, table)
		if err != nil {
			return nil, err
		}
		defer r.Close()
		rows = r
	}
	var cols []editColumn
	for rows.Next() {
		var c editColumn
		if err := rows.Scan(&c.name, &c.typ, &c.primary, &c.generated, &c.nullable); err != nil {
			return nil, err
		}
		cols = append(cols, c)
	}
	return cols, rows.Err()
}
