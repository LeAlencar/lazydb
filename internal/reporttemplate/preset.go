package reporttemplate

import (
	"errors"
	"io"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/BurntSushi/toml"
	"github.com/lealencar/lazydb/internal/config"
)

const (
	presetSuffix   = ".preset.toml"
	MaxPresetBytes = 64 << 10
)

// A preset always owns a freshly loaded template. Defaults stay private to
// this invocation, even if a later command selects the same SQL by name.
type Preset struct {
	Template  *Template
	Mask      []string
	Formats   []string
	ThemePath string
}

func ListPresets() ([]string, error) {
	return list(presetSuffix)
}

// PresetReport reads only the declared reference. It works even if the
// template has since moved or its parameter types no longer match defaults.
func PresetReport(name string) (string, error) {
	_, data, err := readPreset(name)
	if err != nil {
		return "", err
	}
	var ref struct {
		Report string `toml:"report"`
	}
	meta, err := toml.Decode(string(data), &ref)
	if err != nil || !meta.IsDefined("report") || !ValidName(ref.Report) {
		return "", errors.New("invalid preset reference")
	}
	return ref.Report, nil
}

func readPreset(name string) (string, []byte, error) {
	if !ValidName(name) {
		return "", nil, errors.New("invalid preset name, see report presets")
	}
	dir, err := directory()
	if err != nil {
		return "", nil, err
	}
	unreadable := errors.New("expected a private, regular report preset up to 64 KiB")
	f, err := openDefinition(dir, name+presetSuffix, errors.New("unknown preset, see report presets"), unreadable)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return "", nil, unreadable
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxPresetBytes+1))
	if err != nil || len(data) > MaxPresetBytes {
		return "", nil, unreadable
	}
	return dir, data, nil
}

func LoadPreset(name string) (*Preset, error) {
	dir, data, err := readPreset(name)
	if err != nil {
		return nil, err
	}
	var file struct {
		Report   string         `toml:"report"`
		Defaults map[string]any `toml:"defaults"`
		Mask     []string       `toml:"mask"`
		Formats  []string       `toml:"formats"`
		Theme    string         `toml:"theme"`
	}
	invalid := errors.New("invalid report preset TOML, use report, mask, formats and optional defaults and theme")
	meta, err := toml.Decode(string(data), &file)
	if err != nil || len(meta.Undecoded()) != 0 || !ValidName(file.Report) || len(file.Mask) == 0 || len(file.Formats) == 0 {
		return nil, invalid
	}
	// TOML struct matching accepts case variants. Never let another spelling
	// of a field silently replace the reviewed masks or template.
	for _, key := range meta.Keys() {
		if !slices.Contains([]string{"report", "defaults", "mask", "formats", "theme"}, key[0]) {
			return nil, invalid
		}
	}
	p := &Preset{Mask: file.Mask, Formats: file.Formats}
	if meta.IsDefined("theme") {
		if !config.ValidThemeFile(file.Theme) || !slices.Contains(file.Formats, "html") {
			return nil, errors.New("preset theme requires a local NAME.json beside the preset and HTML output")
		}
		p.ThemePath = filepath.Join(dir, file.Theme)
	}
	p.Template, err = Load(file.Report)
	if err != nil {
		return nil, err
	}
	if err := p.Template.setDefaults(file.Defaults); err != nil {
		return nil, err
	}
	return p, nil
}

// Check every default, including ones overridden on the command line. TOML
// integers and booleans already have the types used for driver bindings.
func (t *Template) setDefaults(defaults map[string]any) error {
	for name, value := range defaults {
		p, ok := t.byName[name]
		if !ok {
			return errors.New("unknown parameter in report preset defaults")
		}
		var valid bool
		switch v := value.(type) {
		case int64:
			valid = p.Type == "int"
		case bool:
			valid = p.Type == "bool"
		case string:
			if p.Type == "text" || p.Type == "date" || p.Type == "month" {
				_, valid = p.Parse(v)
			}
		}
		if !valid {
			return errors.New("invalid report preset default, check the saved parameter types")
		}
	}
	t.defaults = defaults
	for i, p := range t.Parameters {
		_, supplied := defaults[p.Name]
		t.Parameters[i].Required = !supplied
	}
	return nil
}
