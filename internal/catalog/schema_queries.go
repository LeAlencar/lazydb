package catalog

import (
	"context"
	"errors"

	"github.com/lealencar/lazydb/internal/db"
)

// All statements are fixed catalog reads. No application identifiers or SQL
// obtained from either connection are interpolated or executed.
type schemaQuery struct {
	kind, fields, sql string
}

func schemaQueries(ctx context.Context, b db.Backend) ([]schemaQuery, error) {
	switch b.Driver() {
	case "sqlite":
		return sqliteSchema, nil
	case "postgres":
		return postgresSchema, nil
	case "mysql", "mariadb":
		// Either URL scheme can point to either server. Probe the catalog
		// rather than assuming MySQL's expression and enforcement fields.
		r, err := b.ReadQuery(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.COLUMNS
			WHERE TABLE_SCHEMA='information_schema' AND TABLE_NAME='STATISTICS' AND COLUMN_NAME='EXPRESSION')`, 1)
		if err != nil || len(r.Rows) != 1 {
			return nil, errors.New("cannot determine index catalog capabilities")
		}
		return mysqlSchema(r.Rows[0][0] == "1"), nil
	case "sqlserver":
		return sqlServerSchema, nil
	case "oracle":
		return oracleSchema, nil
	default:
		return nil, errors.New("schema comparison unavailable for this driver")
	}
}

// SQLite exposes the declaration text but no structured CHECK catalog. Keep
// the text private and use the PRAGMAs for column and key order, including
// rowid aliases and implicit foreign key targets.
var sqliteSchema = []schemaQuery{
	{"object", "type definition strict without_rowid", `
		SELECT t.name,'',t.type,s.sql,t.strict,t.wr FROM pragma_table_list() t
		JOIN main.sqlite_schema s ON s.name=t.name AND s.type IN ('table','view')
		WHERE t.schema=? AND t.type IN ('table','view','virtual') AND substr(t.name,1,7)<>'sqlite_'`},
	{"column", "position type nullable default generated", `
		SELECT ?1,name,cid+1,type,"notnull"=0 AND NOT (
			pk=1 AND upper(type)='INTEGER' AND NOT EXISTS (
				SELECT 1 FROM pragma_index_list(?1,'main') WHERE origin='pk'
			)),dflt_value,hidden
		FROM pragma_table_xinfo(?1,'main') WHERE hidden<>1`},
	{"index", "unique columns directions collations partial definition", `
		SELECT ?1,i.name,i."unique",c.name,CASE WHEN c.desc THEN 'DESC' ELSE 'ASC' END,
			c.coll,i.partial,s.sql
		FROM pragma_index_list(?1,'main') i
		JOIN pragma_index_xinfo(i.name,'main') c ON c.key=1
		LEFT JOIN main.sqlite_schema s ON s.type='index' AND s.name=i.name
		ORDER BY i.name,c.seqno`},
	{"primary_key", "columns", `
		SELECT ?1,'',name FROM pragma_table_xinfo(?1,'main') WHERE pk>0 ORDER BY pk`},
	{"unique", "columns", `
		SELECT ?1,i.name,c.name FROM pragma_index_list(?1,'main') i
		JOIN pragma_index_info(i.name,'main') c WHERE i.origin='u' ORDER BY i.name,c.seqno`},
	{"foreign_key", "columns target_schema target_table target_columns on_update on_delete", `
		SELECT ?1,'fk_'||f.id,f."from",'main',f."table",COALESCE(f."to",p.name),f.on_update,f.on_delete
		FROM pragma_foreign_key_list(?1,'main') f
		LEFT JOIN pragma_table_xinfo(f."table",'main') p ON f."to" IS NULL AND p.pk=f.seq+1
		ORDER BY f.id,f.seq`},
}

const pgRelations = `
	FROM pg_catalog.pg_class t JOIN pg_catalog.pg_namespace n ON n.oid=t.relnamespace`
const pgScope = `
	WHERE n.nspname=$1 AND t.relkind IN ('r','v','p','m','f')`

var postgresSchema = []schemaQuery{
	{"object", "type definition", `
		SELECT t.relname,'',CASE t.relkind WHEN 'v' THEN 'view' WHEN 'm' THEN 'materialized view'
			WHEN 'f' THEN 'foreign table' WHEN 'p' THEN 'partitioned table' ELSE 'table' END,
			CASE WHEN t.relkind IN ('v','m') THEN pg_catalog.pg_get_viewdef(t.oid) END` + pgRelations + pgScope},
	{"column", "position type nullable default identity generated collation", `
		SELECT t.relname,a.attname,row_number() OVER (PARTITION BY t.oid ORDER BY a.attnum),
			pg_catalog.format_type(a.atttypid,a.atttypmod),NOT a.attnotnull,
			pg_catalog.pg_get_expr(d.adbin,d.adrelid),a.attidentity,a.attgenerated,NULLIF(a.attcollation,0)::regcollation::text` + pgRelations + `
		JOIN pg_catalog.pg_attribute a ON a.attrelid=t.oid
		LEFT JOIN pg_catalog.pg_attrdef d ON d.adrelid=t.oid AND d.adnum=a.attnum` + pgScope + `
		  AND a.attnum>0 AND NOT a.attisdropped`},
	{"index", "unique columns included definition valid", `
		SELECT t.relname,i.relname,x.indisunique,a.attname,k.pos>x.indnkeyatts,
			pg_catalog.pg_get_indexdef(i.oid),x.indisvalid` + pgRelations + `
		JOIN pg_catalog.pg_index x ON x.indrelid=t.oid
		JOIN pg_catalog.pg_class i ON i.oid=x.indexrelid
		CROSS JOIN LATERAL unnest(x.indkey) WITH ORDINALITY k(num,pos)
		LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid=t.oid AND a.attnum=k.num` + pgScope + `
		ORDER BY t.oid,i.oid,k.pos`},
	{"primary_key unique foreign_key check exclusion", "kind columns target_schema target_table target_columns definition validated", `
		SELECT t.relname,c.conname,CASE c.contype WHEN 'p' THEN 'primary_key' WHEN 'u' THEN 'unique'
			WHEN 'f' THEN 'foreign_key' WHEN 'c' THEN 'check' WHEN 'x' THEN 'exclusion' END,
			a.attname,rn.nspname,rt.relname,ra.attname,pg_catalog.pg_get_constraintdef(c.oid),c.convalidated` + pgRelations + `
		JOIN pg_catalog.pg_constraint c ON c.conrelid=t.oid
		LEFT JOIN LATERAL unnest(c.conkey,c.confkey) WITH ORDINALITY k(num,ref,pos) ON true
		LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid=t.oid AND a.attnum=k.num
		LEFT JOIN pg_catalog.pg_class rt ON rt.oid=c.confrelid
		LEFT JOIN pg_catalog.pg_namespace rn ON rn.oid=rt.relnamespace
		LEFT JOIN pg_catalog.pg_attribute ra ON ra.attrelid=rt.oid AND ra.attnum=k.ref` + pgScope + `
		  AND c.contype IN ('p','u','f','c','x') ORDER BY t.oid,c.oid,k.pos`},
}

func mysqlSchema(expressions bool) []schemaQuery {
	expression, enforced, checkTable := "NULL", "NULL", " AND cc.TABLE_NAME=tc.TABLE_NAME"
	if expressions {
		expression, enforced, checkTable = "s.EXPRESSION", "tc.ENFORCED", ""
	}
	return []schemaQuery{
		{"object", "type definition", `
			SELECT t.TABLE_NAME,'',CASE t.TABLE_TYPE WHEN 'VIEW' THEN 'view' WHEN 'BASE TABLE' THEN 'table'
				ELSE t.TABLE_TYPE END,v.VIEW_DEFINITION
			FROM information_schema.TABLES t LEFT JOIN information_schema.VIEWS v
				ON v.TABLE_SCHEMA=t.TABLE_SCHEMA AND v.TABLE_NAME=t.TABLE_NAME
			WHERE t.TABLE_SCHEMA=? AND t.TABLE_TYPE IN ('BASE TABLE','VIEW','SYSTEM VERSIONED')`},
		{"column", "position type nullable default extra generated_expression collation", `
			SELECT TABLE_NAME,COLUMN_NAME,ORDINAL_POSITION,COLUMN_TYPE,IS_NULLABLE='YES',
				COLUMN_DEFAULT,EXTRA,NULLIF(GENERATION_EXPRESSION,''),COLLATION_NAME
			FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=?`},
		{"index", "unique columns directions prefix_lengths expressions method", `
			SELECT s.TABLE_NAME,s.INDEX_NAME,s.NON_UNIQUE=0,s.COLUMN_NAME,s.COLLATION,s.SUB_PART,
				` + expression + `,s.INDEX_TYPE FROM information_schema.STATISTICS s
			WHERE s.TABLE_SCHEMA=? ORDER BY s.TABLE_NAME,s.INDEX_NAME,s.SEQ_IN_INDEX`},
		{"primary_key unique foreign_key", "kind columns target_schema target_table target_columns on_update on_delete", `
			SELECT tc.TABLE_NAME,tc.CONSTRAINT_NAME,CASE tc.CONSTRAINT_TYPE WHEN 'PRIMARY KEY' THEN 'primary_key'
				WHEN 'UNIQUE' THEN 'unique' ELSE 'foreign_key' END,k.COLUMN_NAME,k.REFERENCED_TABLE_SCHEMA,
				k.REFERENCED_TABLE_NAME,k.REFERENCED_COLUMN_NAME,r.UPDATE_RULE,r.DELETE_RULE
			FROM information_schema.TABLE_CONSTRAINTS tc
			LEFT JOIN information_schema.KEY_COLUMN_USAGE k ON k.TABLE_SCHEMA=tc.TABLE_SCHEMA
				AND k.TABLE_NAME=tc.TABLE_NAME AND k.CONSTRAINT_NAME=tc.CONSTRAINT_NAME
			LEFT JOIN information_schema.REFERENTIAL_CONSTRAINTS r ON r.CONSTRAINT_SCHEMA=tc.TABLE_SCHEMA
				AND r.TABLE_NAME=tc.TABLE_NAME AND r.CONSTRAINT_NAME=tc.CONSTRAINT_NAME
			WHERE tc.TABLE_SCHEMA=? AND tc.CONSTRAINT_TYPE IN ('PRIMARY KEY','UNIQUE','FOREIGN KEY')
			ORDER BY tc.TABLE_NAME,tc.CONSTRAINT_NAME,k.ORDINAL_POSITION`},
		{"check", "expression enforced", `
			SELECT tc.TABLE_NAME,tc.CONSTRAINT_NAME,cc.CHECK_CLAUSE,` + enforced + `
			FROM information_schema.TABLE_CONSTRAINTS tc
			LEFT JOIN information_schema.CHECK_CONSTRAINTS cc ON cc.CONSTRAINT_SCHEMA=tc.CONSTRAINT_SCHEMA
				AND cc.CONSTRAINT_NAME=tc.CONSTRAINT_NAME` + checkTable + `
			WHERE tc.TABLE_SCHEMA=? AND tc.CONSTRAINT_TYPE='CHECK'`},
	}
}

const msRelations = `
	FROM sys.objects o JOIN sys.schemas s ON s.schema_id=o.schema_id`
const msScope = `
	WHERE s.name=@p1 AND o.type IN ('U','V') AND o.is_ms_shipped=0`

var sqlServerSchema = []schemaQuery{
	{"object", "type definition", `
		SELECT o.name,'',CASE WHEN o.type='V' THEN 'view' ELSE 'table' END,
			CASE WHEN o.type='V' THEN OBJECT_DEFINITION(o.object_id) END` + msRelations + msScope},
	{"column", "position type length precision scale nullable default identity computed generated_expression collation hidden", `
		SELECT o.name,c.name,ROW_NUMBER() OVER (PARTITION BY o.object_id ORDER BY c.column_id),
			t.name,c.max_length,c.precision,c.scale,c.is_nullable,OBJECT_DEFINITION(c.default_object_id),
			c.is_identity,c.is_computed,cc.definition,c.collation_name,c.is_hidden` + msRelations + `
		JOIN sys.columns c ON c.object_id=o.object_id
		LEFT JOIN sys.types t ON t.user_type_id=c.user_type_id
		LEFT JOIN sys.computed_columns cc ON cc.object_id=c.object_id AND cc.column_id=c.column_id` + msScope},
	{"index", "unique columns included directions method filtered predicate disabled", `
		SELECT o.name,i.name,i.is_unique,c.name,ic.is_included_column,
			CASE WHEN ic.is_descending_key=1 THEN 'DESC' ELSE 'ASC' END,i.type_desc,
			i.has_filter,i.filter_definition,i.is_disabled` + msRelations + `
		JOIN sys.indexes i ON i.object_id=o.object_id
		LEFT JOIN sys.index_columns ic ON ic.object_id=o.object_id AND ic.index_id=i.index_id
		LEFT JOIN sys.columns c ON c.object_id=o.object_id AND c.column_id=ic.column_id` + msScope + `
		  AND i.index_id>0 AND i.is_hypothetical=0
		ORDER BY o.object_id,i.index_id,ic.is_included_column,ic.key_ordinal,ic.index_column_id`},
	{"primary_key unique", "kind columns", `
		SELECT o.name,k.name,CASE k.type WHEN 'PK' THEN 'primary_key' ELSE 'unique' END,c.name` + msRelations + `
		JOIN sys.key_constraints k ON k.parent_object_id=o.object_id
		LEFT JOIN sys.index_columns ic ON ic.object_id=o.object_id AND ic.index_id=k.unique_index_id AND ic.key_ordinal>0
		LEFT JOIN sys.columns c ON c.object_id=o.object_id AND c.column_id=ic.column_id` + msScope + `
		ORDER BY o.object_id,k.object_id,ic.key_ordinal`},
	{"foreign_key", "columns target_schema target_table target_columns on_update on_delete disabled untrusted", `
		SELECT o.name,f.name,a.name,SCHEMA_NAME(t.schema_id),t.name,b.name,
			f.update_referential_action_desc,f.delete_referential_action_desc,f.is_disabled,f.is_not_trusted` + msRelations + `
		JOIN sys.foreign_keys f ON f.parent_object_id=o.object_id
		LEFT JOIN sys.foreign_key_columns k ON k.constraint_object_id=f.object_id
		LEFT JOIN sys.tables t ON t.object_id=f.referenced_object_id
		LEFT JOIN sys.columns a ON a.object_id=o.object_id AND a.column_id=k.parent_column_id
		LEFT JOIN sys.columns b ON b.object_id=t.object_id AND b.column_id=k.referenced_column_id` + msScope + `
		ORDER BY o.object_id,f.object_id,k.constraint_column_id`},
	{"check", "expression disabled untrusted", `
		SELECT o.name,c.name,c.definition,c.is_disabled,c.is_not_trusted` + msRelations + `
		JOIN sys.check_constraints c ON c.parent_object_id=o.object_id` + msScope},
	{"default", "columns expression", `
		SELECT o.name,d.name,c.name,d.definition` + msRelations + `
		JOIN sys.default_constraints d ON d.parent_object_id=o.object_id
		LEFT JOIN sys.columns c ON c.object_id=o.object_id AND c.column_id=d.parent_column_id` + msScope},
}

// Keep Oracle LONG columns last in each projection. In particular, the VC
// variants of SEARCH_CONDITION and DATA_DEFAULT can silently truncate text.
var oracleSchema = []schemaQuery{
	{"object", "type definition", `
		SELECT o.OBJECT_NAME,' ',CASE WHEN o.OBJECT_TYPE='VIEW' THEN 'view' ELSE 'table' END,v.TEXT
		FROM SYS.ALL_OBJECTS o LEFT JOIN SYS.ALL_VIEWS v ON v.OWNER=o.OWNER AND v.VIEW_NAME=o.OBJECT_NAME
		WHERE o.OWNER=:1 AND o.OBJECT_TYPE IN ('TABLE','VIEW') AND o.SUBOBJECT_NAME IS NULL`},
	{"column", "position type type_owner length char_length char_used precision scale nullable identity generated collation default", `
		SELECT c.TABLE_NAME,c.COLUMN_NAME,c.COLUMN_ID,c.DATA_TYPE,c.DATA_TYPE_OWNER,c.DATA_LENGTH,
			c.CHAR_LENGTH,c.CHAR_USED,c.DATA_PRECISION,c.DATA_SCALE,c.NULLABLE,c.IDENTITY_COLUMN,c.VIRTUAL_COLUMN,c.COLLATION,c.DATA_DEFAULT
		FROM SYS.ALL_TAB_COLS c WHERE c.OWNER=:1 AND (c.HIDDEN_COLUMN='NO' OR c.USER_GENERATED='YES')`},
	{"index", "unique columns directions method status expressions", `
		SELECT i.TABLE_NAME,i.INDEX_NAME,i.UNIQUENESS,c.COLUMN_NAME,c.DESCEND,i.INDEX_TYPE,i.STATUS,e.COLUMN_EXPRESSION
		FROM SYS.ALL_INDEXES i
		LEFT JOIN SYS.ALL_IND_COLUMNS c ON c.INDEX_OWNER=i.OWNER AND c.INDEX_NAME=i.INDEX_NAME
		LEFT JOIN SYS.ALL_IND_EXPRESSIONS e ON e.INDEX_OWNER=i.OWNER AND e.INDEX_NAME=i.INDEX_NAME
			AND e.COLUMN_POSITION=c.COLUMN_POSITION
		WHERE i.TABLE_OWNER=:1 ORDER BY i.OWNER,i.INDEX_NAME,c.COLUMN_POSITION`},
	{"primary_key unique foreign_key check", "kind columns target_schema target_table target_columns on_delete status validated deferrable deferred expression", `
		SELECT k.TABLE_NAME,k.CONSTRAINT_NAME,CASE k.CONSTRAINT_TYPE WHEN 'P' THEN 'primary_key'
			WHEN 'U' THEN 'unique' WHEN 'R' THEN 'foreign_key' ELSE 'check' END,
			a.COLUMN_NAME,k.R_OWNER,b.TABLE_NAME,b.COLUMN_NAME,k.DELETE_RULE,k.STATUS,k.VALIDATED,
			k.DEFERRABLE,k.DEFERRED,k.SEARCH_CONDITION
		FROM SYS.ALL_CONSTRAINTS k
		LEFT JOIN SYS.ALL_CONS_COLUMNS a ON a.OWNER=k.OWNER AND a.CONSTRAINT_NAME=k.CONSTRAINT_NAME
		LEFT JOIN SYS.ALL_CONS_COLUMNS b ON b.OWNER=k.R_OWNER AND b.CONSTRAINT_NAME=k.R_CONSTRAINT_NAME
			AND b.POSITION=a.POSITION
		WHERE k.OWNER=:1 AND k.CONSTRAINT_TYPE IN ('P','U','R','C')
		ORDER BY k.CONSTRAINT_NAME,a.POSITION,a.COLUMN_NAME`},
}
