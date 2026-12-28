package mcpserver

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

const (
	MaxGrantReportRows  = maxReportRows
	MaxGrantReportBytes = maxReportBytes
)

// ReportGrantOptions are operator inputs. Only the name and formats are public.
type ReportGrantOptions struct {
	Name, Directory  string
	Formats, Columns []string
}

var errGrantReport = errcode.InvalidInput.New("use one reviewed report, a private absolute output directory, distinct CSV, HTML or XLSX formats, required masks and positive MCP limits")

// Keep the output location, selectors and review fingerprints out of receipts.
type grantOutput struct {
	Directory    string   `json:"directory"`
	Columns      []string `json:"columns"`
	DirectoryID  string   `json:"directory_id"`
	TemplateHash string   `json:"template_hash"`
	ProfileHash  string   `json:"profile_hash"`
	ScopeHash    string   `json:"scope_hash"`
}

func CreateReportGrant(scope GrantScope, ttl time.Duration, opts ReportGrantOptions) (Grant, error) {
	if len(scope.Tools) != 0 || !utf8.ValidString(opts.Directory) {
		return Grant{}, errGrantReport
	}
	scope.Tools = []string{"run_report"}
	g := newGrant(scope, ttl)
	g.Report, g.Formats = opts.Name, opts.Formats
	g.Output = &grantOutput{Directory: opts.Directory, Columns: opts.Columns}
	return g.create()
}

func (g grantFile) configureReport(file *policyFile) error {
	if !slices.Equal(g.Tools, []string{"run_report"}) {
		return errGrantReport
	}
	file.Mode = "reports-only"
	file.Reports = []string{g.Report}
	file.Output = &reportOutput{
		Directory: g.Output.Directory, Formats: g.Formats,
		MaxRows: g.MaxRows, MaxBytes: g.MaxBytes,
		Masks: []reportMask{{Report: g.Report, Columns: g.Output.Columns}},
	}
	return nil
}

func (g grantFile) pinReport(p *Policy, c config.Connection) error {
	s, err := p.loadReports()
	if err != nil {
		return errGrantReport
	}
	defer s.close()
	id, err := grantDirectoryID(s.root)
	if err != nil {
		return errGrantReport
	}
	g.Output.DirectoryID = id
	if g.Report != "" {
		g.Output.TemplateHash = s.templates[g.Report].SourceHash()
	}
	g.Output.ProfileHash = reportProfileHash(c, g.Report)
	g.Output.ScopeHash = g.scopeHash()
	if g.Output.ProfileHash == "" || g.Output.ScopeHash == "" {
		return errGrantReport
	}
	return nil
}

// Detect edits to the reviewed settings even before the first session opens.
// The private store remains the trust boundary.
func (g grantFile) scopeHash() string {
	output := *g.Output
	output.ScopeHash = ""
	g.Output = &output
	return fingerprint(g)
}

// Bind the saved target definition and only this report's required masks.
// Do not resolve providers, read environment values or include passwords.
func reportProfileHash(c config.Connection, report string) string {
	required := c.RequiredReportMasks(report)
	c.Password, c.ReportMasks = "", config.Connection{}.ReportMasks
	return fingerprint(struct {
		Profile  config.Connection
		Required []string
	}{c, required})
}

func fingerprint(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// Check the actual handles and bytes loaded by Serve as well as the current
// files at admission. A swap during startup must not change what gets run.
func (o *grantOutput) matches(root *os.Root, t *reporttemplate.Template) bool {
	id, err := grantDirectoryID(root)
	if err != nil || id != o.DirectoryID {
		return false
	}
	if t == nil {
		return o.TemplateHash == ""
	}
	return t.SourceHash() == o.TemplateHash
}

func (b *grantBinding) reportAllowed() bool {
	root, err := (&reportOutput{Directory: b.output.Directory}).open()
	if err != nil {
		return false
	}
	defer root.Close()
	if b.report == "" {
		return b.output.matches(root, nil)
	}
	t, err := reporttemplate.Load(b.report)
	return err == nil && b.output.matches(root, t)
}
