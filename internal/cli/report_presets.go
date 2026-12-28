package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/spf13/pflag"
)

func presetGuide() any {
	return map[string]any{
		"source":          "Private reports/NAME.preset.toml beside config.json. Set report, mask and formats. Optional defaults and local HTML theme.",
		"max_bytes":       reporttemplate.MaxPresetBytes,
		"offline":         []string{"report presets", "report describe --preset NAME"},
		"preview":         "--conn PROFILE report preview --preset NAME [--limit N]",
		"run":             "--conn PROFILE report run --preset NAME --output-dir DIR",
		"explicit_target": true,
		"parameters":      "Store only non-secret defaults. --param overrides one typed value for this invocation.",
		"mask":            "Required in preview and export. --mask adds columns.",
		"outputs":         "Choose --output-dir DIR or new file paths for every preset format.",
	}
}

// Resolve the reviewed settings before ordinary flag validation. The same
// mask parser, template binding and output checks then serve both commands.
func (o *options) preparePreset(f *pflag.FlagSet) (*reporttemplate.Preset, error) {
	if !f.Changed("preset") {
		return nil, nil
	}
	batch := f.Arg(0) == "batch" && f.Arg(1) == "report"
	if f.NArg() != 2 || isReportCompare(f) || isReportDeliver(f) || !batch && !executesTemplate(f) && !(f.Arg(0) == "report" && f.Arg(1) == "describe") {
		return nil, errors.New("use --preset NAME in place of the report name with report describe, preview, run, incremental or batch report")
	}
	if f.Changed("output-format") || f.Changed("chart") {
		return nil, errors.New("a report preset fixes the formats, omit --output-format and --chart")
	}
	preset, err := reporttemplate.LoadPreset(o.presetName)
	if err != nil {
		return nil, err
	}
	if !validReportFormats(preset.Formats) {
		return nil, errors.New("choose each preset format once from " + strings.Join(reportFormats, ", "))
	}
	if f.Changed("title") && !slices.Contains(preset.Formats, "html") {
		return nil, errors.New("overriding a preset title requires HTML output")
	}
	if batch || isIncremental(f) || f.Arg(1) == "run" && !o.suggestions.review {
		if f.Changed("output-dir") {
			o.outputFormats = preset.Formats
		} else {
			for _, format := range reportFormats {
				if f.Changed(format) != slices.Contains(preset.Formats, format) {
					return nil, errors.New("choose --output-dir or new files for exactly the preset formats")
				}
			}
		}
	}
	if preset.ThemePath != "" {
		o.reportTheme, err = export.LoadReportTheme(preset.ThemePath)
		if err != nil {
			return nil, err
		}
	}
	o.maskArgs = slices.Concat(preset.Mask, o.maskArgs)
	return preset, nil
}

func (p printer) describePreset(name string, preset *reporttemplate.Preset) int {
	t := preset.Template
	p.audit.Result(len(t.Parameters), false)
	masks := 0
	for _, list := range preset.Mask {
		masks += strings.Count(list, ",") + 1
	}
	if p.machine {
		return output(p.out, p.err, map[string]any{
			"name": name, "report": t.Name, "parameters": t.Parameters,
			"mask_count": masks, "formats": preset.Formats, "has_theme": preset.ThemePath != "",
		})
	}
	theme := "default theme"
	if preset.ThemePath != "" {
		theme = "custom theme"
	}
	if _, err := fmt.Fprintf(p.out, "%s · report %s · masks %d · %s · %s\n", name, t.Name, masks, strings.Join(preset.Formats, ", "), theme); err != nil {
		return report(p.err, false, 1, err)
	}
	r := &db.QueryResult{Columns: []string{"Parameter", "Type", "Value"}}
	for _, param := range t.Parameters {
		source := "preset default"
		if param.Required {
			source = "required"
		}
		r.Rows = append(r.Rows, []string{param.Name, param.Type, source})
	}
	if err := p.table(r); err != nil {
		return report(p.err, false, 1, err)
	}
	return 0
}
