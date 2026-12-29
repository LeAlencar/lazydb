package mcpserver

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
)

// WithProfile pins the selected profile's required masks for this session.
// Only named templates have profile mask rules. Keep credentials out of Policy.
func (p *Policy) WithProfile(c config.Connection) (*Policy, error) {
	if p.grant != nil && c.Production {
		return nil, errGrantProfile
	}
	if c.Name != p.profile || c.Validate() != nil {
		return nil, errPolicy
	}
	if b := p.grant; b != nil && b.output != nil {
		// LoadGrant already applied these required masks. Recheck the
		// profile actually selected by the launcher before resolving it.
		if reportProfileHash(c, b.report) != b.output.ProfileHash {
			return nil, errGrantProfile
		}
		return p, nil
	}
	bound := *p
	if p.writesFiles() {
		c.Password = ""
		bound.targetHash = fingerprint(c)
	}
	bound.masks = maps.Clone(p.masks)
	for name, mask := range p.masks {
		bound.masks[name] = mask.WithRequired(c.RequiredReportMasks(name))
	}
	return &bound, nil
}

type reportOutput struct {
	Directory string       `toml:"directory"`
	Formats   []string     `toml:"formats"`
	MaxRows   int          `toml:"max_rows"`
	MaxBytes  int64        `toml:"max_bytes"`
	Masks     []reportMask `toml:"masks"`
}

type reportMask struct {
	Report  string   `toml:"report"`
	Columns []string `toml:"columns"`
}

// ReportFormats lists the export formats supported by MCP policies and grants.
func ReportFormats() []string { return []string{"csv", "html", "xlsx"} }

func (p *Policy) configureReports(output *reportOutput) error {
	if p.tools["list_reports"] || p.tools["describe_report"] || p.tools["run_report"] {
		if len(p.reports) == 0 || len(p.reports) > 32 {
			return errPolicy
		}
	}
	if !p.tools["run_report"] {
		if output != nil {
			return errPolicy
		}
		return nil
	}
	if output == nil || len(output.Masks) != len(p.reports) {
		return errPolicy
	}
	p.masks = make(map[string]export.Mask)
	for _, entry := range output.Masks {
		if _, seen := p.masks[entry.Report]; seen || !p.reports[entry.Report] || len(entry.Columns) == 0 {
			return errPolicy
		}
		mask, err := export.ParseMask(entry.Columns)
		if err != nil {
			return errPolicy
		}
		p.masks[entry.Report] = mask
	}
	return p.configureOutput(output)
}

func (p *Policy) configureOutput(output *reportOutput) error {
	if !filepath.IsAbs(output.Directory) || filepath.Clean(output.Directory) != output.Directory ||
		output.MaxRows < 1 || output.MaxRows > maxReportRows || output.MaxBytes < 1 || output.MaxBytes > maxReportBytes ||
		len(output.Formats) == 0 {
		return errPolicy
	}
	formats := make(map[string]bool)
	for _, format := range output.Formats {
		if formats[format] || !slices.Contains(ReportFormats(), format) {
			return errPolicy
		}
		formats[format] = true
	}
	output.MaxRows = p.rowLimit(output.MaxRows)
	if p.limits.MaxBytes != nil {
		output.MaxBytes = min(output.MaxBytes, *p.limits.MaxBytes)
	}
	p.output = output
	return nil
}

// Pin the operator's existing directory for the session. Changing the path
// later must not redirect a write or an interrupted run's cleanup.
func (o *reportOutput) open() (*os.Root, error) {
	info, err := os.Lstat(o.Directory)
	if err != nil || !info.IsDir() {
		return nil, errPolicy
	}
	root, err := os.OpenRoot(o.Directory)
	if err != nil {
		return nil, errPolicy
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) || runtime.GOOS != "windows" && opened.Mode().Perm()&0077 != 0 {
		root.Close()
		return nil, errPolicy
	}
	return root, nil
}
