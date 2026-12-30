package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

type exportRequest struct {
	RequestID   string `json:"request_id,omitempty" jsonschema:"Use current Unix seconds, a hyphen and 32 random lowercase hex digits. Valid for 24 hours. Reuse only with identical inputs."`
	RecoverOnly bool   `json:"recover_only,omitempty" jsonschema:"Set true with the original request_id and arguments after losing a reply. Never starts an export. Approval still applies."`
}

func (r exportRequest) receiptOnly() bool { return r.RecoverOnly }

// Bind the selected TOML grant, including its public discovery selector.
// The path, settings and input are hashed together, never written to disk.
type policySource struct {
	Path, Public, Digest string
}

type exportCallKey struct{}

const errExportInProgress = toolError("export in progress, check again with recover_only")

type exportCall struct {
	id      string
	bound   *Policy
	reports *reportService
	report  string
	record  exportRecord
	owner   bool
	keep    bool
}

func trackedExport(ctx context.Context) *exportCall {
	c, _ := ctx.Value(exportCallKey{}).(*exportCall)
	if c == nil || c.id == "" {
		return nil
	}
	return c
}

func recoveredExport(ctx context.Context) *export.Summary {
	if c := trackedExport(ctx); c != nil {
		return c.record.Receipt
	}
	return nil
}

// Reserve before review or provider lookup. A second caller can only recover
// an accepted receipt through the same tool and its usual approval gate.
func prepareExport(ctx context.Context, w *workspace, t tools, tool string, args any) error {
	var request exportRequest
	var report string
	switch in := args.(type) {
	case runReportArgs:
		request, report = in.exportRequest, in.Name
		in.RecoverOnly = false
		args = in
	case sqlExportArgs:
		request = in.exportRequest
		in.RecoverOnly = false
		args = in
	default:
		return errcode.PermissionDenied.Wrap(errDenied)
	}
	if request.RequestID == "" && !request.RecoverOnly {
		return nil
	}
	expiry, err := exportExpiry(request.RequestID)
	if err != nil {
		return err
	}
	if !time.Now().Before(expiry) || expiry.After(time.Now().Add(exportLifetime+time.Minute)) {
		return errcode.Failed.Wrap(errExportUnknown)
	}
	if w != nil {
		_, t.policy, err = w.profile()
		if err != nil {
			return errcode.PermissionDenied.Wrap(errDenied)
		}
		t.reports = w.reports
	}
	p := t.policy
	call := exportCall{id: request.RequestID, bound: p, reports: t.reports, report: report}
	if !p.tools[tool] || t.reports == nil {
		return errcode.PermissionDenied.Wrap(errDenied)
	}
	var templateHash, grant string
	if in, ok := args.(runReportArgs); ok {
		template := t.reports.templates[report]
		if template == nil || p.masks[report].SelectorCount() == 0 {
			return errReport
		}
		if _, err := template.Args(in.Params); err != nil {
			return errReport
		}
		templateHash = template.SourceHash()
	} else if err := validateQuery(args.(sqlExportArgs).SQL); err != nil {
		return err
	}
	if !call.current(ctx) {
		return errcode.PermissionDenied.Wrap(errDenied)
	}
	if p.grant != nil {
		grant = p.grant.output.ScopeHash
	}
	dir, err := grantDirectoryID(t.reports.root)
	if err != nil {
		return errcode.PermissionDenied.Wrap(errDenied)
	}
	source := p.source
	if source.Path != "" {
		source.Path, err = filepath.Abs(source.Path)
		if err != nil {
			return errcode.PermissionDenied.Wrap(errDenied)
		}
	}
	binding := fingerprint([]any{tool, args, grant, source, p.profile, p.targetHash, templateHash, dir, w != nil && w.review != nil})
	if binding == "" {
		return errcode.Failed.Wrap(errExportStore)
	}
	if request.RecoverOnly {
		call.record, err = lookupExport(ctx, call.id, expiry)
	} else {
		call.record, call.owner, err = reserveExport(ctx, call.id, expiry, tool, binding)
	}
	if err != nil {
		return errcode.Failed.Wrap(err)
	}
	if !call.owner {
		r := call.record
		if r.Status == "unknown" || r.Status == "expired" {
			return errcode.Failed.Wrap(errExportUnknown)
		}
		if r.Binding != binding || r.Tool != tool {
			return errcode.PermissionDenied.Wrap(errDenied)
		}
		switch r.Status {
		case "completed":
		case "in_progress":
			return errcode.Failed.Wrap(errExportInProgress)
		case "failed":
			return errcode.Failed.Wrap(toolError("export failed and files were cleaned up, use a new request_id for a new export"))
		default:
			return errcode.Failed.Wrap(errExportUnknown)
		}
	}
	*ctx.Value(exportCallKey{}).(*exportCall) = call
	return nil
}

// Repeat live authorization at the execution and release boundaries. Task
// grants already pin the directory, template, profile and full grant record.
func (c *exportCall) current(ctx context.Context) bool {
	p := c.bound
	if p.interrupted(ctx) != nil || c.reports.root == nil {
		return false
	}
	if p.grant != nil {
		return p.grant.output != nil
	}
	var live *Policy
	if p.source.Public == "" {
		live, _ = LoadPolicy(p.source.Path)
	} else if d, err := LoadDiscovery(p.source.Path); err == nil {
		live = d.grants[p.source.Public]
	}
	if live == nil || live.source != p.source || p.targetHash == "" {
		return false
	}
	_, bound, err := (&workspace{policy: live}).profile()
	if err != nil || bound.targetHash != p.targetHash {
		return false
	}
	template, err := reporttemplate.Load(c.report)
	if err != nil || c.reports.templates[c.report] == nil || template.SourceHash() != c.reports.templates[c.report].SourceHash() {
		return false
	}
	root, err := p.output.open()
	if err != nil {
		return false
	}
	defer root.Close()
	pinned, err := c.reports.root.Stat(".")
	dir, statErr := root.Stat(".")
	return err == nil && statErr == nil && os.SameFile(pinned, dir)
}

// Called only after the SDK and middleware have accepted the encoded receipt.
// Once the commit is attempted its outcome may be uncertain. Keep the files
// even if SQLite cannot confirm it, never roll back a possibly durable receipt.
func (c *exportCall) complete(ctx context.Context, data json.RawMessage) error {
	if !time.Now().Before(c.record.ExpiresAt) {
		return errExportUnknown
	}
	if !c.owner {
		if !c.current(ctx) {
			return errDenied
		}
		return nil
	}
	var receipt export.Summary
	if json.Unmarshal(data, &receipt) != nil || syncExportDir(c.reports.root) != nil {
		return errExportStore
	}
	db, err := exportDB(true)
	if err != nil {
		return errExportStore
	}
	defer db.Close()
	if !c.current(ctx) {
		return errDenied
	}
	if !time.Now().Before(c.record.ExpiresAt) {
		return errExportUnknown
	}
	c.keep = true
	if c.record.finish(db, c.id, "completed", &receipt) != nil {
		_ = c.record.finish(db, c.id, "indeterminate", nil)
		return errExportUnknown
	}
	if !c.current(ctx) {
		return errDenied
	}
	return nil
}

// export.Report also cleans up internal failures before returning a pending
// handle. Verify every reserved name is absent before claiming safe cleanup.
func (c *exportCall) failed(clean bool) error {
	status := "failed"
	for _, format := range c.bound.output.Formats {
		if _, err := c.reports.root.Lstat(c.record.FileID + "." + format); !errors.Is(err, os.ErrNotExist) {
			clean = false
		}
	}
	if !clean || syncExportDir(c.reports.root) != nil {
		status = "indeterminate"
	}
	db, err := exportDB(true)
	if err != nil {
		return errExportStore
	}
	defer db.Close()
	if c.record.finish(db, c.id, status, nil) != nil || status == "indeterminate" {
		return errExportUnknown
	}
	return nil
}
