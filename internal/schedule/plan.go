package schedule

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/BurntSushi/toml"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

// Definition is the complete allowlist of inputs saved at enable time. No
// SQL, target URLs, parameter values, credentials or commands are accepted.
type Definition struct {
	Profile   string   `toml:"profile" json:"profile"`
	Report    string   `toml:"report" json:"report,omitempty"`
	Preset    string   `toml:"preset" json:"preset,omitempty"`
	Formats   []string `toml:"formats" json:"formats,omitempty"`
	Directory string   `toml:"directory" json:"directory"`
	Daily     string   `toml:"daily" json:"daily,omitempty"`
	Weekly    string   `toml:"weekly" json:"weekly,omitempty"`
	Monthly   string   `toml:"monthly" json:"monthly,omitempty"`
	Cron      string   `toml:"cron" json:"cron,omitempty"`
	Zone      string   `toml:"zone" json:"zone"`
	Timeout   string   `toml:"timeout" json:"timeout"`
	Limit     int      `toml:"limit" json:"limit"`
}

type Plan struct {
	Definition
	Name         string      `json:"name"`
	Status       string      `json:"status"`
	Source       string      `json:"profile_source"`
	ProfileMasks int         `json:"profile_masks"`
	PresetMasks  int         `json:"preset_masks"`
	Parameters   int         `json:"parameter_count"`
	HasTheme     bool        `json:"has_theme"`
	NextRuns     []time.Time `json:"next_runs"`
}

const maxPlan = 16 << 10

var (
	errPlan        = errors.New("expected a private schedule TOML file up to 16 KiB with profile, report and formats or preset, directory, exactly one of daily, weekly, monthly or cron, zone and optional timeout and limit")
	errProfile     = errors.New("choose an exact non-production saved profile using an environment variable, secret reference or absolute SQLite file")
	errDestination = errors.New("choose an existing private directory with an absolute local path")
	errFormats     = errors.New("use distinct report formats from csv, html, pdf, xlsx and parquet")
	errChanged     = errors.New("saved report or profile changed, review the schedule and enable a new plan")
)

func readPlan(path string) (Definition, error) {
	var d Definition
	if strings.Contains(path, "://") || strings.HasPrefix(filepath.ToSlash(path), "//") {
		return d, errPlan
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || !private(info) || info.Size() > maxPlan {
		return d, errPlan
	}
	f, err := os.Open(path)
	if err != nil {
		return d, errPlan
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return d, errPlan
	}
	data, err := io.ReadAll(io.LimitReader(f, maxPlan+1))
	if err != nil || len(data) > maxPlan {
		return d, errPlan
	}
	d.Timeout = "15s"
	meta, err := toml.Decode(string(data), &d)
	if err != nil || len(meta.Undecoded()) > 0 || meta.IsDefined("report") == meta.IsDefined("preset") ||
		meta.IsDefined("formats") != meta.IsDefined("report") || meta.IsDefined("limit") && d.Limit < 1 {
		return d, errPlan
	}
	calendars := 0
	for _, k := range meta.Keys() {
		// TOML's struct decoder also matches field names case-insensitively.
		switch k[0] {
		case "daily", "weekly", "monthly", "cron":
			calendars++
		case "profile", "report", "preset", "formats", "directory", "zone", "timeout", "limit":
		default:
			return d, errPlan
		}
	}
	if calendars != 1 {
		return d, errCalendar
	}
	return d, nil
}

// Only this short-lived value can hold a resolved template or profile.
// Rebuild it before every run and compare with the enabled definition.
type prepared struct {
	plan        Plan
	fingerprint string
	profile     config.Connection
	template    *reporttemplate.Template
	options     export.Options
}

func (d Definition) timeout() (time.Duration, error) {
	dur, err := time.ParseDuration(d.Timeout)
	if err != nil || dur < time.Second || dur > time.Hour {
		return 0, errors.New("schedule timeout must be between 1s and 1h")
	}
	return dur, nil
}

func (d Definition) prepare(name string, now time.Time) (*prepared, error) {
	clock, err := d.clock()
	if err != nil {
		return nil, err
	}
	if _, err := d.timeout(); err != nil {
		return nil, err
	}
	if !config.ValidReportName(name) || (d.Report == "") == (d.Preset == "") || d.Limit < 0 {
		return nil, errPlan
	}
	if !filepath.IsAbs(d.Directory) || filepath.Clean(d.Directory) != d.Directory ||
		strings.Contains(d.Directory, "://") || strings.HasPrefix(filepath.ToSlash(d.Directory), "//") ||
		strings.IndexFunc(d.Directory, unicode.IsControl) >= 0 {
		return nil, errDestination
	}
	p := &prepared{plan: Plan{Definition: d, Name: name, Status: "planned", NextRuns: clock.next(now)}}
	if len(p.plan.NextRuns) != 3 {
		return nil, errors.New("choose calendar days and local times with at least three runs in the next 20 years")
	}
	var masks []string
	var themePath string
	if d.Preset != "" {
		preset, err := reporttemplate.LoadPreset(d.Preset)
		if err != nil || d.Formats != nil {
			return nil, errors.New("choose a valid private preset and omit report and formats")
		}
		p.template, masks, themePath = preset.Template, preset.Mask, preset.ThemePath
		p.plan.Report, p.plan.Formats = p.template.Name, preset.Formats
	} else {
		p.template, err = reporttemplate.Load(d.Report)
		if err != nil {
			return nil, errors.New("choose a valid saved report")
		}
	}
	if err := p.setOutputs(name); err != nil {
		return nil, err
	}
	p.options.Limit = d.Limit
	p.options.Args, err = p.template.Args(nil)
	if err != nil {
		return nil, errors.New("use a preset with typed defaults for every required parameter")
	}
	p.plan.Parameters = len(p.template.Parameters)
	p.options.Mask, err = export.ParseMask(masks)
	if err != nil {
		return nil, errors.New("invalid preset masks")
	}
	p.plan.PresetMasks = p.options.Mask.SelectorCount()

	cfg, err := config.Load()
	if err != nil {
		return nil, errProfile
	}
	index, err := cfg.Find(d.Profile)
	if err != nil || cfg.IsClientAlias(d.Profile) {
		return nil, errProfile
	}
	c := cfg.Connections[index]
	if c.Validate() != nil || c.Production || c.Keyring != "" || c.Password != "" {
		return nil, errProfile
	}
	switch {
	case c.HasSecretRef():
		p.plan.Source = "secret_ref"
	case c.Env != "":
		p.plan.Source = "env"
	case c.Driver == "sqlite" && filepath.IsAbs(c.Database):
		p.plan.Source = "sqlite"
	default:
		return nil, errProfile
	}
	p.profile = c
	if p.options.HTML != "" && themePath == "" {
		themePath, err = reporttemplate.ProfileThemePath(cfg, c.Name)
		if err != nil {
			return nil, err
		}
	}
	if themePath != "" {
		p.options.Theme, err = export.LoadReportTheme(themePath)
		if err != nil {
			return nil, errors.New("cannot load the report theme")
		}
		p.plan.HasTheme = true
	}
	required := c.RequiredReportMasks(p.template.Name)
	p.plan.ProfileMasks = len(required)
	p.options.Mask = p.options.Mask.WithRequired(required)

	// Pin the effective report, defaults, mask rules and target reference,
	// without copying the underlying material to the schedule. Rotating a
	// credential at the same reference does not change this digest.
	h := sha256.New()
	if err := json.NewEncoder(h).Encode([]any{
		d, c.Driver, c.Env, c.Database, c.SecretRef, c.OPFields, c.SSH,
		p.template, p.template.SQL("postgres"), p.options.Args, masks, required, p.plan.Formats, themePath,
	}); err != nil {
		return nil, errPlan
	}
	p.fingerprint = hex.EncodeToString(h.Sum(nil))
	return p, nil
}

func (p *prepared) setOutputs(base string) error {
	if len(p.plan.Formats) == 0 {
		return errFormats
	}
	for i, format := range p.plan.Formats {
		if slices.Contains(p.plan.Formats[:i], format) {
			return errFormats
		}
		file := base + "." + format
		switch format {
		case "csv":
			p.options.CSV = file
		case "html":
			p.options.HTML = file
		case "pdf":
			p.options.PDF = file
		case "xlsx":
			p.options.XLSX = file
		case "parquet":
			p.options.Parquet = file
		default:
			return errFormats
		}
	}
	return nil
}
