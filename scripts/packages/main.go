// Command packages prepares package manager manifests from local release files.
// It never executes an archive member, invokes a package manager or uses the network.
package main

import (
	"bytes"
	"embed"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
)

func main() {
	version := flag.String("version", "", "stable release tag (vMAJOR.MINOR.PATCH)")
	checksums := flag.String("checksums", "", "path to the release's sha256sums.txt")
	out := flag.String("out", "", "new output directory under an existing parent")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: packages -version TAG -checksums FILE -out DIR ARCHIVE...")
		flag.PrintDefaults()
		fmt.Fprintln(os.Stderr, "Pass all six Linux, macOS and Windows release archives (amd64 and arm64).")
	}
	flag.Parse()
	if *version == "" || *checksums == "" || *out == "" || flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := generate(*version, *checksums, *out, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "packages:", err)
		os.Exit(1)
	}
}

type asset struct {
	URL, SHA256 string
}

type release struct {
	Tag, Version string
	Assets       map[string]asset
}

// Only canonical stable versions and verified hexadecimal hashes enter the
// templates. No user-supplied path is ever interpolated into a package.
var stable = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

//go:embed templates/*
var templates embed.FS

func generate(tag, sums, out string, paths []string) error {
	if len(tag) > 64 || !stable.MatchString(tag) {
		return errors.New("expected a stable vMAJOR.MINOR.PATCH release tag")
	}
	assets, err := verify(tag, sums, paths)
	if err != nil {
		return err
	}
	r := release{Tag: tag, Version: tag[1:], Assets: assets}
	tmpl, err := template.New("").Option("missingkey=error").
		Funcs(template.FuncMap{"upper": strings.ToUpper}).
		ParseFS(templates, "templates/*")
	if err != nil {
		return err
	}
	winget := "winget/manifests/l/LeAlencar/lazydb/" + r.Version + "/LeAlencar.lazydb"
	files := []struct{ template, path string }{
		{"lazydb.rb", "homebrew/Formula/lazydb.rb"},
		{"PKGBUILD", "aur/lazydb-bin/PKGBUILD"},
		{"lazydb.json", "scoop/bucket/lazydb.json"},
		{"version.yaml", winget + ".yaml"},
		{"installer.yaml", winget + ".installer.yaml"},
		{"locale.yaml", winget + ".locale.en-US.yaml"},
	}
	// Refuse to overwrite an existing destination, even an empty directory.
	out = filepath.Clean(out)
	if err := os.Mkdir(out, 0755); err != nil {
		return fmt.Errorf("create new output directory: %w", err)
	}
	for _, f := range files {
		var buf bytes.Buffer
		err := tmpl.ExecuteTemplate(&buf, f.template, r)
		path := filepath.Join(out, f.path)
		if err == nil {
			err = os.MkdirAll(filepath.Dir(path), 0755)
		}
		if err == nil {
			err = os.WriteFile(path, buf.Bytes(), 0644)
		}
		if err != nil {
			os.RemoveAll(out)
			return fmt.Errorf("write %s: %w", f.path, err)
		}
	}
	return nil
}
