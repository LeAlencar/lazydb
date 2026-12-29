package export

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxReportThemeBytes = 16 << 10
	MaxLogoBytes        = 256 << 10
	MaxLogoSide         = 1024
)

// ReportTheme contains only validated presentation data. No file paths,
// profile settings or SQL definitions are needed while streaming rows.
type ReportTheme struct {
	sourceHash                     [sha256.Size]byte
	brand, title, subtitle, footer string
	primary, accent, onPrimary     string
	logoPNG                        string
	locale                         reportLocale
}

// SourceHash includes the validated theme file and its optional embedded
// logo so a retry can detect a change to either without reopening them.
func (t *ReportTheme) SourceHash() string {
	if t == nil {
		return ""
	}
	return hex.EncodeToString(t.sourceHash[:])
}

// LoadReportTheme validates the complete theme before opening any output.
func LoadReportTheme(path string) (*ReportTheme, error) {
	if strings.Contains(path, "://") || strings.HasPrefix(filepath.ToSlash(path), "//") {
		return nil, errors.New("expected a local report theme file")
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, errors.New("cannot open report theme directory")
	}
	defer root.Close()
	raw, err := readThemeFile(root, filepath.Base(path), MaxReportThemeBytes)
	if err != nil {
		return nil, fmt.Errorf("report theme: %w", err)
	}

	t := &ReportTheme{primary: "#183943", accent: "#0d8273"}
	var logo string
	if err := t.decodeTheme(raw, map[string]*string{
		"brand": &t.brand, "title": &t.title, "subtitle": &t.subtitle, "footer": &t.footer,
		"primary": &t.primary, "accent": &t.accent, "logo": &logo,
		"language": &t.locale.language, "date_format": &t.locale.dateFormat,
		"number_format": &t.locale.numberFormat, "currency": &t.locale.currency,
	}); err != nil {
		return nil, err
	}
	if err := t.locale.prepare(); err != nil {
		return nil, err
	}
	primary, err := themeRGB(t.primary)
	if err != nil {
		return nil, err
	}
	if _, err := themeRGB(t.accent); err != nil {
		return nil, err
	}
	t.onPrimary = headerText(primary)
	if logo != "" {
		t.logoPNG, err = loadLogo(root, logo)
		if err != nil {
			return nil, fmt.Errorf("report theme logo: %w", err)
		}
	}
	t.sourceHash = sha256.Sum256(append(raw, t.logoPNG...))
	return t, nil
}

func readThemeFile(root *os.Root, name string, limit int) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular file without symlinks")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, errors.New("cannot open file")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("file changed while opening")
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, errors.New("cannot read file")
	}
	if len(raw) > limit {
		return nil, fmt.Errorf("file exceeds %d bytes", limit)
	}
	return raw, nil
}

// Decode the object token by token to reject duplicate keys, case
// variations and nulls. Never quote theme values in diagnostics.
func (t *ReportTheme) decodeTheme(raw []byte, fields map[string]*string) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	start, err := d.Token()
	if err != nil || start != json.Delim('{') || !utf8.Valid(raw) || !json.Valid(raw) {
		return errors.New("expected a UTF-8 JSON object for report theme")
	}
	version := false
	for d.More() {
		key, _ := d.Token()
		value, _ := d.Token()
		if key == "columns" {
			if value != json.Delim('{') || t.locale.columns != nil {
				return errors.New("expected one report theme columns object")
			}
			t.locale.columns = make(map[string]string)
			for d.More() {
				k, _ := d.Token()
				label, _ := k.(string)
				var hint string
				if strings.TrimSpace(label) == "" || strings.IndexFunc(label, unicode.IsControl) >= 0 ||
					t.locale.columns[label] != "" || d.Decode(&hint) != nil || (hint != "date" && hint != "number" && hint != "currency") {
					return errors.New("report theme columns require unique labels mapped to date, number or currency")
				}
				t.locale.columns[label] = hint
			}
			d.Token() // closing brace of the validated JSON object
			continue
		}
		if key == "version" {
			if version || value != json.Number("1") {
				return errors.New("expected a single report theme version of 1")
			}
			version = true
			continue
		}
		name, _ := key.(string)
		dst := fields[name]
		if dst == nil {
			return errors.New("unknown or duplicate report theme field")
		}
		s, ok := value.(string)
		if !ok || strings.TrimSpace(s) == "" || strings.ContainsAny(s, "<>") || strings.IndexFunc(s, unicode.IsControl) >= 0 {
			return fmt.Errorf("report theme %s must be nonempty plain text without markup or control characters", name)
		}
		*dst = s
		delete(fields, name)
	}
	if !version {
		return errors.New("report theme requires version 1")
	}
	return nil
}

func themeRGB(s string) ([]byte, error) {
	if len(s) == 7 && s[0] == '#' {
		if rgb, err := hex.DecodeString(s[1:]); err == nil {
			return rgb, nil
		}
	}
	return nil, errors.New("report theme primary and accent must use #RRGGBB")
}

// Prefer white labels when they meet a 4.5:1 contrast ratio, otherwise
// use black. The accent is decorative and never carries text.
func headerText(rgb []byte) string {
	linear := func(v byte) float64 {
		x := float64(v) / 255
		if x <= .04045 {
			return x / 12.92
		}
		return math.Pow((x+.055)/1.055, 2.4)
	}
	luminance := .2126*linear(rgb[0]) + .7152*linear(rgb[1]) + .0722*linear(rgb[2])
	if 1.05/(luminance+.05) >= 4.5 {
		return "#ffffff"
	}
	return "#000000"
}

func loadLogo(root *os.Root, name string) (string, error) {
	if !filepath.IsLocal(name) || strings.ContainsAny(name, `/\:`) {
		return "", errors.New("expected a PNG filename beside the theme")
	}
	raw, err := readThemeFile(root, name, MaxLogoBytes)
	if err != nil {
		return "", err
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width > MaxLogoSide || cfg.Height > MaxLogoSide {
		return "", fmt.Errorf("expected a PNG up to %d pixels per side", MaxLogoSide)
	}
	// Re-encode only pixels. Discard metadata and bytes after the image.
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", errors.New("invalid PNG")
	}
	var clean bytes.Buffer
	if err := png.Encode(&clean, img); err != nil || clean.Len() > MaxLogoBytes {
		return "", fmt.Errorf("cannot embed PNG within %d bytes", MaxLogoBytes)
	}
	return base64.StdEncoding.EncodeToString(clean.Bytes()), nil
}
