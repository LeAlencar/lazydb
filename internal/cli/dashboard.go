package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/chart"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/spf13/pflag"
)

const (
	maxLayoutBytes = 64 << 10
	maxSections    = export.MaxPackageSections
)

func dashboardGuide() any {
	return map[string]any{
		"read_only": true, "explicit_target": true, "shared_snapshot": false,
		"layout":               "Local JSON file with title and sections. Each section requires name, report and limit. Optional mask array, metric boolean or chart object with kind, x, y and unit.",
		"parameters":           "Bind each shared parameter once using --param NAME=VALUE. Types must agree across saved reports.",
		"max_layout_bytes":     maxLayoutBytes,
		"max_sections":         maxSections,
		"max_rows_per_section": chart.MaxRows,
		"section_result":       []string{"name", "report", "limit", "row_count", "complete", "truncated"},
		"result":               []string{"files", "complete", "shared_snapshot", "sections"},
		"failure":              "A truncated section succeeds with complete=false. Errors discard the whole file.",
	}
}

func (o options) validateDashboard(f *pflag.FlagSet) error {
	targets := 0
	var invalid bool
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "conn", "dsn", "sqlite":
			targets++
			if strings.TrimSpace(flag.Value.String()) == "" {
				invalid = true
			}
		case "demo":
			if o.demo {
				targets++
			}
		case "file", "html", "timeout", "json", "format", "param":
		default:
			invalid = true
		}
	})
	if targets != 1 {
		return errors.New("dashboard requires one explicit --conn, --dsn, --sqlite or --demo target")
	}
	if invalid || f.NArg() != 1 || o.file == "" || o.file == "-" || o.htmlPath == "" || o.htmlPath == "-" ||
		o.timeout <= 0 || o.format != "" && o.format != "json" && o.format != "table" {
		return errors.New("usage: lazydb dashboard -f LAYOUT.json --html NEW.html [--param NAME=VALUE]... [--json] with one explicit target")
	}
	return nil
}

type dashboardLayout struct {
	Title    string          `json:"title"`
	Sections []layoutSection `json:"sections"`
}

type layoutSection struct {
	Name   string      `json:"name"`
	Report string      `json:"report"`
	Limit  int         `json:"limit"`
	Mask   []string    `json:"mask"`
	Chart  *chart.Spec `json:"chart"`
	Metric bool        `json:"metric"`

	id    string // Public identifier for report packages only.
	bound *boundReport
	mask  export.Mask
}

// encoding/json accepts duplicate keys and case variants. Reject them before
// decoding so a second mask cannot silently replace the first.
func validLayoutValue(d *json.Decoder, depth int) bool {
	if depth > 5 {
		return false
	}
	token, err := d.Token()
	if err != nil || token == nil {
		return false
	}
	switch token {
	case json.Delim('{'):
		seen := make(map[string]bool)
		for d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || seen[name] || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz") != "" {
				return false
			}
			if !validLayoutValue(d, depth+1) {
				return false
			}
			seen[name] = true
		}
	case json.Delim('['):
		for d.More() {
			if !validLayoutValue(d, depth+1) {
				return false
			}
		}
	default:
		return true
	}
	_, err = d.Token()
	return err == nil
}

func validHeading(text string) bool {
	return len(text) <= 256 && strings.TrimSpace(text) != "" && strings.IndexFunc(text, unicode.IsControl) < 0
}

func readLayout(path string, layout any) error {
	unreadable := errors.New("expected a regular UTF-8 JSON layout up to 64 KiB")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxLayoutBytes {
		return unreadable
	}
	f, err := os.Open(path)
	if err != nil {
		return unreadable
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxLayoutBytes+1))
	if err != nil || len(raw) > maxLayoutBytes || !utf8.Valid(raw) {
		return unreadable
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if !validLayoutValue(json.NewDecoder(bytes.NewReader(raw)), 0) || d.Decode(layout) != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("invalid layout JSON, use unique lowercase fields and no nulls")
	}
	return nil
}

func loadDashboard(path string, params []string) (*dashboardLayout, error) {
	var layout dashboardLayout
	if err := readLayout(path, &layout); err != nil {
		return nil, err
	}
	if !validHeading(layout.Title) || len(layout.Sections) < 1 || len(layout.Sections) > maxSections {
		return nil, fmt.Errorf("dashboard requires a title and 1 to %d sections", maxSections)
	}
	if err := layout.prepare(params); err != nil {
		return nil, err
	}
	return &layout, nil
}

func (layout *dashboardLayout) prepare(params []string) error {
	values := make(map[string]string)
	for _, arg := range params {
		name, _, ok := strings.Cut(arg, "=")
		if !ok || name == "" || values[name] != "" {
			return errors.New("supply each --param NAME=VALUE once")
		}
		values[name] = arg
	}
	names := make(map[string]bool)
	types := make(map[string]string)
	templates := make(map[string]*reporttemplate.Template)
	for i := range layout.Sections {
		s := &layout.Sections[i]
		name := strings.TrimSpace(s.Name)
		if !validHeading(s.Name) || names[name] || s.Limit < 1 || s.Limit > chart.MaxRows {
			return fmt.Errorf("section %d requires a unique name and limit from 1 to %d", i+1, chart.MaxRows)
		}
		names[name] = true
		if s.Metric && (s.Chart != nil || s.Limit != 1) {
			return fmt.Errorf("section %d needs limit 1 and no chart for a metric", i+1)
		}
		if s.Chart != nil {
			if err := s.Chart.Validate(); err != nil {
				return fmt.Errorf("section %d: %w", i+1, err)
			}
		}
		mask, err := export.ParseMask(s.Mask)
		if err != nil {
			return fmt.Errorf("invalid mask in section %d", i+1)
		}
		s.mask = mask
		t := templates[s.Report]
		if t == nil {
			t, err = reporttemplate.Load(s.Report)
			if err != nil && s.id != "" {
				return fmt.Errorf("section %d requires a valid local saved report, see report list", i+1)
			}
			if err != nil {
				return fmt.Errorf("section %d: %w", i+1, err)
			}
			templates[s.Report] = t
		}
		var selected []string
		for _, p := range t.Parameters {
			if prev := types[p.Name]; prev != "" && prev != p.Type {
				return fmt.Errorf("conflicting parameter types in section %d", i+1)
			}
			types[p.Name] = p.Type
			if v, ok := values[p.Name]; ok {
				selected = append(selected, v)
			}
		}
		args, err := t.Args(selected)
		if err != nil && s.id != "" {
			return fmt.Errorf("check typed --param values for section %d with report describe", i+1)
		}
		if err != nil {
			return fmt.Errorf("section %d: %w", i+1, err)
		}
		s.bound = &boundReport{Template: t, args: args}
	}
	for name := range values {
		if _, ok := types[name]; !ok {
			return errors.New("unknown --param name")
		}
	}
	return nil
}

func (p printer) dashboard(ctx context.Context, pool db.Backend, layout *dashboardLayout, path string) error {
	var sections []export.DashboardSection
	for _, s := range layout.Sections {
		sections = append(sections, export.DashboardSection{
			Name: s.Name, Report: s.Report, Limit: s.Limit, Chart: s.Chart, Metric: s.Metric,
			Read: func(ctx context.Context) (*db.QueryResult, error) {
				return export.ReadBounded(ctx, pool, s.bound.SQL(pool.Driver()), s.Limit, s.mask, s.bound.args...)
			},
		})
	}
	receipt, err := export.Dashboard(ctx, path, layout.Title, sections)
	if err != nil {
		return err
	}
	var rows int
	for _, section := range receipt.Sections {
		rows += section.RowCount
	}
	p.audit.Result(rows, !receipt.Complete)
	if p.machine {
		return json.NewEncoder(p.out).Encode(receipt)
	}
	for _, s := range receipt.Sections {
		status := "complete"
		if s.Truncated {
			status = "truncated"
		}
		if _, err := fmt.Fprintf(p.out, "%s · %s · %s\n", render.Cell(s.Name), db.RowCountLabel(s.RowCount), status); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintln(p.out, render.Cell(path))
	return err
}
