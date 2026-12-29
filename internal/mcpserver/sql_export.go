package mcpserver

import (
	"context"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
)

// SQLExportTool is available only via a dedicated, reviewed task grant.
// Keep it out of both the TOML policy and ordinary task tool allowlists.
const SQLExportTool = "propose_export"

var errGrantSQLExport = errcode.InvalidInput.New("use only --tool propose_export with --allow-sql, a private output directory, distinct CSV, HTML or XLSX formats, required masks and positive MCP limits")

func CreateSQLExportGrant(scope GrantScope, ttl time.Duration, directory string, formats, columns []string) (Grant, error) {
	if !scope.AllowSQL || !utf8.ValidString(directory) {
		return Grant{}, errGrantSQLExport
	}
	g := newGrant(scope, ttl)
	g.Formats = formats
	g.Output = &grantOutput{Directory: directory, Columns: columns}
	return g.create()
}

// Validate both capabilities on every read of the record. Start with no
// ordinary tools so authority to propose SQL never grants an unmasked query.
func (g grantFile) compileSQLExport(file policyFile) (*Policy, error) {
	if !slices.Equal(g.Tools, []string{SQLExportTool}) || g.Report != "" || g.Output == nil || g.Output.TemplateHash != "" {
		return nil, errGrantSQLExport
	}
	file.Tools = []string{}
	p, err := file.compile()
	if err != nil {
		return nil, errGrantSQLExport
	}
	p.exportMask, err = export.ParseMask(g.Output.Columns)
	if err != nil || p.exportMask.SelectorCount() == 0 || p.configureOutput(&reportOutput{
		Directory: g.Output.Directory, Formats: g.Formats, MaxRows: g.MaxRows, MaxBytes: g.MaxBytes,
	}) != nil {
		return nil, errGrantSQLExport
	}
	p.tools[SQLExportTool] = true
	return p, nil
}

type sqlExportArgs struct {
	exportRequest
	SQL string `json:"sql" jsonschema:"One read-only statement starting with SELECT, WITH or VALUES, subject to driver restrictions and a fresh operator decision."`
}

func (t tools) proposeExport(ctx context.Context, in sqlExportArgs) (export.Summary, error) {
	if t.policy.grant == nil || !t.policy.tools[SQLExportTool] || t.policy.exportMask.SelectorCount() == 0 {
		return export.Summary{}, errcode.PermissionDenied.Wrap(errDenied)
	}
	if receipt := recoveredExport(ctx); receipt != nil {
		return *receipt, nil
	}
	return t.writeReport(ctx, "", in.SQL, nil, t.policy.exportMask)
}
