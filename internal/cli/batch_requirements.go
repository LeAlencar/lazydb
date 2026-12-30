package cli

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

// Keep row reads and query execution outside the checker's interface.
type batchCatalog interface {
	ListSchemas(context.Context) ([]string, error)
	ListTables(context.Context, string) ([]db.TableInfo, error)
	DescribeTable(context.Context, string, string) ([]db.ColumnInfo, error)
}

func unknownCheck(stage string, err error) (string, []batchCheckReason) {
	reason := batchCheckReason{Code: stage}
	if errors.Is(err, errors.ErrUnsupported) {
		reason.Code = "unsupported_metadata"
	} else if err != nil {
		reason.ErrorCode = errcode.Classify(err, errcode.Failed)
	}
	return "unknown", []batchCheckReason{reason}
}

// Read each catalog at most once per target. A failed lookup can return
// partial metadata. Never use it to assert a match or a missing object.
func checkRequirements(ctx context.Context, pool batchCatalog, requirements []reporttemplate.Requirement) (string, []batchCheckReason) {
	schemas, err := pool.ListSchemas(ctx)
	if err != nil || len(schemas) == 0 {
		return unknownCheck("schemas_unavailable", err)
	}
	tables := make(map[string]map[string]bool)
	columns := make(map[[2]string]map[string]string)
	// Several columns may depend on the same missing schema or table.
	missing := make(map[[2]string]bool)
	reasons := []batchCheckReason{}
	status := "compatible"
	for _, r := range requirements {
		if err := ctx.Err(); err != nil {
			return unknownCheck("interrupted", err)
		}
		key := [2]string{r.Schema, r.Table}
		schemaKey := [2]string{r.Schema, ""}
		if missing[schemaKey] || missing[key] {
			continue
		}
		if !slices.Contains(schemas, r.Schema) {
			missing[schemaKey] = true
			reasons = append(reasons, batchCheckReason{Code: "missing_schema", Schema: r.Schema})
			continue
		}
		if tables[r.Schema] == nil {
			list, err := pool.ListTables(ctx, r.Schema)
			if err != nil || list == nil {
				return unknownCheck("tables_unavailable", err)
			}
			names := make(map[string]bool)
			for _, t := range list {
				if t.Schema == r.Schema {
					if t.Name == "" || names[t.Name] {
						return unknownCheck("tables_unavailable", nil)
					}
					names[t.Name] = true
				}
			}
			tables[r.Schema] = names
		}
		if !tables[r.Schema][r.Table] {
			missing[key] = true
			reasons = append(reasons, batchCheckReason{Code: "missing_table", Schema: r.Schema, Table: r.Table})
			continue
		}
		if columns[key] == nil {
			list, err := pool.DescribeTable(ctx, r.Schema, r.Table)
			if err != nil || len(list) == 0 {
				return unknownCheck("columns_unavailable", err)
			}
			types := make(map[string]string)
			for _, c := range list {
				if _, duplicate := types[c.Name]; c.Name == "" || duplicate {
					return unknownCheck("columns_unavailable", nil)
				}
				types[c.Name] = c.DataType
			}
			columns[key] = types
		}
		got, ok := columns[key][r.Column]
		reason := batchCheckReason{Schema: r.Schema, Table: r.Table, Column: r.Column}
		switch {
		case !ok:
			reason.Code = "missing_column"
		case r.Type != "" && strings.TrimSpace(got) == "":
			status, reason.Code = "unknown", "type_unavailable"
		case r.Type != "" && got != r.Type:
			reason.Code = "type_mismatch"
		default:
			continue
		}
		reasons = append(reasons, reason)
	}
	if status == "compatible" && len(reasons) > 0 {
		status = "incompatible"
	}
	return status, reasons
}
