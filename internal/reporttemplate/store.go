// Package reporttemplate loads reviewed SQL with typed value markers.
// Definitions cannot select a connection, output file or executable.
package reporttemplate

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lealencar/lazydb/internal/config"
)

const MaxBytes = 1 << 20

var (
	errDirectory = errors.New("cannot access the reports directory beside config.json")
	errRead      = errors.New("cannot read report template")
)

func directory() (string, error) {
	path, err := config.Path()
	if err != nil {
		return "", errDirectory
	}
	dir := filepath.Join(filepath.Dir(path), "reports")
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil || !info.IsDir() {
		return "", errDirectory
	}
	return dir, nil
}

// List returns names only, without opening any template or profile.
func List() ([]string, error) {
	return list(".sql")
}

func list(suffix string) ([]string, error) {
	names := []string{}
	dir, err := directory()
	if err != nil || dir == "" {
		return names, err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, errDirectory
	}
	for _, file := range files {
		name, ok := strings.CutSuffix(file.Name(), suffix)
		if ok && ValidName(name) && file.Type().IsRegular() {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, nil
}

// ValidName checks a saved report identifier without accessing the filesystem.
func ValidName(name string) bool {
	return config.ValidReportName(name)
}

// ProfileThemePath needs a valid, unambiguous assignment only when a
// theme applies. Unrelated workspaces cannot affect an unbranded report.
func ProfileThemePath(cfg *config.Config, profile string) (string, error) {
	for _, client := range cfg.Clients {
		if client.ReportTheme != "" && slices.Contains(client.Profiles, profile) {
			if err := cfg.ValidateClients(); err != nil {
				return "", err
			}
			return ClientThemePath(client.ReportTheme)
		}
	}
	return "", nil
}

func ClientThemePath(theme config.ClientReportTheme) (string, error) {
	dir, err := directory()
	if err != nil || dir == "" || !config.ValidThemeFile(string(theme)) {
		return "", errors.New("expected a local client theme in the reports directory beside config.json")
	}
	return filepath.Join(dir, string(theme)), nil
}

func Load(name string) (*Template, error) {
	if !ValidName(name) {
		return nil, errors.New("invalid report name, see report list")
	}
	dir, err := directory()
	if err != nil {
		return nil, err
	}
	f, err := openDefinition(dir, name+".sql", errors.New("unknown report, see report list"), errRead)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := readSource(f)
	if err != nil {
		return nil, err
	}
	return Parse(name, raw)
}

func readSource(f *os.File) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return "", errRead
	}
	if len(raw) > MaxBytes {
		return "", errors.New("report template exceeds 1 MiB")
	}
	return string(raw), nil
}

func openDefinition(dir, file string, missing, unreadable error) (*os.File, error) {
	if dir == "" {
		return nil, missing
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errDirectory
	}
	defer root.Close()
	return openRegular(root, file, missing, unreadable)
}

func openRegular(root *os.Root, file string, missing, unreadable error) (*os.File, error) {
	info, err := root.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, missing
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, unreadable
	}
	f, err := root.Open(file)
	if err != nil {
		return nil, unreadable
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		f.Close()
		return nil, unreadable
	}
	return f, nil
}
