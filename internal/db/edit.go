package db

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

var (
	errEditReadOnly = errors.New("cannot edit a cell on a read-only connection")
	errEditConflict = errors.New("row changed, disappeared or is ambiguous, refresh the table")
)

// EditCell updates one non-key field from a raw table page. A nil value means
// SQL NULL. The caller keeps its original snapshot until it reloads the page.
func EditCell(ctx context.Context, b Backend, schema, table string, row *QueryResult, rowIndex, colIndex int, value *string) error {
	_, err := EditCellReturning(ctx, b, schema, table, row, rowIndex, colIndex, value)
	return err
}

// EditCellReturning also returns the identity and value verified by the
// transaction. A failed commit never produces a confirmation.
func EditCellReturning(ctx context.Context, b Backend, schema, table string, row *QueryResult, rowIndex, colIndex int, value *string) (*CellEdit, error) {
	var e editTx
	if err := e.save(ctx, b, schema, table, row, rowIndex, colIndex, value); err != nil {
		return nil, err
	}
	return e.confirmed, nil
}

func (e *editTx) save(ctx context.Context, b Backend, schema, table string, row *QueryResult, rowIndex, colIndex int, value *string) error {
	d, err := browserFor(b)
	if err != nil {
		return err
	}
	var pool *sql.DB
	var readOnly bool
	switch b := b.(type) {
	case *postgresBackend:
		readOnly = b.readOnly
	case *sqliteBackend:
		pool, readOnly = b.db, b.readOnly
	case *mysqlBackend:
		pool, readOnly = b.pool, b.readOnly
	case *sqlServer:
		pool, readOnly = b.db, b.readOnly
	case *oracleBackend:
		pool, readOnly = b.pool, b.readOnly
	default:
		return errors.New("cell editing unavailable for this driver")
	}
	if readOnly {
		return errEditReadOnly
	}
	if schema == "" || table == "" || strings.ContainsRune(schema, 0) || strings.ContainsRune(table, 0) ||
		row == nil || rowIndex < 0 || rowIndex >= len(row.Rows) || colIndex < 0 || colIndex >= len(row.Columns) ||
		len(row.Rows[rowIndex]) != len(row.Columns) || rowIndex >= len(row.Nulls) || len(row.Nulls[rowIndex]) != len(row.Columns) {
		return errors.New("missing or incomplete table row")
	}
	e.browser = d
	if d.pg != nil {
		e.pgTx, err = d.pg.Begin(ctx)
		if err != nil {
			return err
		}
		defer e.pgTx.Rollback(context.Background())
		if err := e.apply(ctx, schema, table, row, rowIndex, colIndex, value); err != nil {
			return err
		}
		return e.pgTx.Commit(ctx)
	}
	conn, err := pool.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	e.sqlTx, err = conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer e.sqlTx.Rollback()
	if err := e.apply(ctx, schema, table, row, rowIndex, colIndex, value); err != nil {
		return err
	}
	err = e.sqlTx.Commit()
	if err != nil && d.driver == "sqlite" {
		// SQLite can leave a transaction open after a deferred constraint
		// fails at COMMIT. database/sql has already marked the Tx as done.
		_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
	}
	return err
}

type editTx struct {
	browser
	sqlTx     *sql.Tx
	pgTx      pgx.Tx
	confirmed *CellEdit
}

func (e editTx) exec(ctx context.Context, stmt string, args []any) (int64, error) {
	if e.pgTx != nil {
		tag, err := e.pgTx.Exec(ctx, stmt, append([]any{pgx.QueryExecModeExec}, args...)...)
		return tag.RowsAffected(), err
	}
	result, err := e.sqlTx.ExecContext(ctx, stmt, args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (e editTx) keyCondition(names []string, first int) string {
	terms := make([]string, len(names))
	for k, name := range names {
		terms[k] = name + " = " + e.bind(first+k)
	}
	return strings.Join(terms, " AND ")
}

// Only accept types whose values the browser can round-trip without decoding
// display strings, guessing time zones or losing precision.
func editKind(driver, typ string) string {
	typ = strings.ToLower(typ)
	if driver == "sqlserver" && typ == "text" {
		return "" // Legacy SQL Server text does not support equality.
	}
	if driver == "sqlite" {
		typ, _, _ = strings.Cut(typ, "(")
		typ = strings.TrimSpace(typ)
	}
	switch typ {
	case "text", "varchar", "nvarchar", "varchar2", "nvarchar2", "tinytext", "mediumtext", "longtext":
		return "text"
	case "tinyint", "smallint", "mediumint", "int", "integer", "bigint", "int2", "int4", "int8":
		return "integer"
	case "decimal", "numeric", "number":
		if driver != "sqlite" {
			return "decimal"
		}
	case "uuid", "uniqueidentifier":
		if driver != "sqlite" {
			return "uuid"
		}
	}
	return ""
}

var editInteger = regexp.MustCompile(`^-?[0-9]+$`)
var editDecimal = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

func (e *editTx) apply(ctx context.Context, schema, table string, row *QueryResult, i, j int, value *string) error {
	target := e.quote(schema) + "." + e.quote(table)
	cols, err := e.columns(ctx, schema, table)
	if err != nil {
		return err
	}
	if len(cols) == 0 {
		return errors.New("editing requires a supported base table")
	}
	if len(cols) != len(row.Columns) {
		return errors.New("table columns changed or are hidden, refresh the table")
	}
	var fields, storage []string
	var keys []any
	key := make(map[string]string)
	for k, c := range cols {
		if c.name != row.Columns[k] {
			return errors.New("table columns changed, refresh the table")
		}
		if !c.primary {
			continue
		}
		kind := editKind(e.driver, c.typ)
		if row.IsNull(i, k) || row.IsBinary(i, k) || kind == "" {
			return errors.New("editing requires a complete, non-NULL primary key of supported types")
		}
		name := e.quote(c.name)
		fields = append(fields, name)
		keys = append(keys, row.Rows[i][k])
		key[c.name] = row.Rows[i][k]
		if e.driver == "sqlite" {
			storage = append(storage, "typeof("+name+") = '"+kind+"'")
		}
	}
	if len(keys) == 0 {
		return errors.New("editing requires a declared primary key")
	}
	c := cols[j]
	if c.primary || c.generated {
		return errors.New("primary key, identity and generated columns are read-only")
	}
	kind := editKind(e.driver, c.typ)
	if kind == "" || row.IsBinary(i, j) {
		return errors.New("unsupported column type for editing")
	}
	var next any
	if value == nil {
		if !c.nullable {
			return errors.New("this column does not accept NULL")
		}
	} else {
		if e.driver == "oracle" && *value == "" {
			return errors.New("Oracle stores empty strings as NULL, choose NULL explicitly")
		}
		if kind == "integer" && !editInteger.MatchString(*value) || kind == "decimal" && !editDecimal.MatchString(*value) {
			return errors.New("enter a valid " + kind)
		}
		next = *value
	}

	name := e.quote(c.name)
	// Lock and compare the actual bytes too. SQL equality may ignore case,
	// accents or trailing spaces. SQLite serializes writes within the transaction.
	probe := "SELECT " + strings.Join(fields, ", ") + ", " + name + " FROM " + target
	if e.driver == "sqlserver" {
		probe += " WITH (UPDLOCK)"
	}
	probe += " WHERE " + e.keyCondition(fields, 1)
	switch e.driver {
	case "sqlite":
		// SQLite permits other storage classes even for declared integers.
		storage = append(storage, "("+name+" IS NULL OR typeof("+name+") = '"+kind+"')")
		probe += " AND " + strings.Join(storage, " AND ")
	case "mysql", "mariadb", "postgres", "oracle":
		probe += " FOR UPDATE"
	}
	old, err := e.current(ctx, probe, keys)
	if err != nil {
		return err
	}
	if (old == nil) != row.IsNull(i, j) || old != nil && *old != row.Rows[i][j] {
		return errEditConflict
	}
	if old == nil && value == nil || old != nil && value != nil && sameEditValue(kind, *old, *value) {
		return errors.New("the cell already contains this value")
	}
	args := append([]any{next}, keys...)
	where := e.keyCondition(fields, 2) + " AND " + name
	if old == nil {
		where += " IS NULL"
	} else {
		args = append(args, *old)
		where += " = " + e.bind(len(args))
	}
	update := "UPDATE "
	if e.driver == "sqlite" {
		// Override any schema-level ON CONFLICT REPLACE that could delete a second row.
		update = "UPDATE OR ABORT "
	}
	stmt := update + target + " SET " + name + " = " + e.bind(1) + " WHERE " + where
	n, err := e.exec(ctx, stmt, args)
	if err != nil {
		return err
	}
	if n != 1 {
		return errEditConflict
	}
	// Catch silent truncation, coercion and trigger rewrites before committing.
	stored, err := e.current(ctx, probe, keys)
	if err != nil {
		return err
	}
	if (stored == nil) != (value == nil) || stored != nil && !sameEditValue(kind, *stored, *value) {
		return errors.New("database changed the entered value, edit rolled back")
	}
	e.confirmed = &CellEdit{key: key, column: c.name, value: stored}
	return nil
}

func sameEditValue(kind, a, b string) bool {
	if kind == "decimal" {
		// Fixed-scale columns may pad with zeroes or drop trailing zeroes.
		trim := func(s string) string {
			if strings.Contains(s, ".") {
				return strings.TrimRight(strings.TrimRight(s, "0"), ".")
			}
			return s
		}
		return trim(a) == trim(b)
	}
	return a == b
}

func (e editTx) current(ctx context.Context, stmt string, keys []any) (*string, error) {
	var r *QueryResult
	var err error
	if e.pgTx != nil {
		r, err = query(ctx, e.pgTx, stmt, 1, nil, keys...)
	} else {
		r, err = scanSQLResult(ctx, e.sqlTx, e.driver == "sqlite", stmt, 1, keys...)
	}
	if err != nil {
		return nil, err
	}
	if r.Truncated || len(r.Rows) != 1 || len(r.Rows[0]) != len(keys)+1 {
		return nil, errEditConflict
	}
	for i, key := range keys {
		if r.IsNull(0, i) || r.IsBinary(0, i) || r.Rows[0][i] != key {
			return nil, errEditConflict
		}
	}
	if r.IsNull(0, len(keys)) {
		return nil, nil
	}
	if r.IsBinary(0, len(keys)) {
		return nil, errEditConflict
	}
	return &r.Rows[0][len(keys)], nil
}
