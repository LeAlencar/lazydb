package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/lealencar/lazydb/internal/releasefile"
)

const downloads = "https://github.com/LeAlencar/lazydb/releases/download/"

type target struct{ goos, arch string }

var targets = []target{
	{"linux", "amd64"}, {"linux", "arm64"},
	{"darwin", "amd64"}, {"darwin", "arm64"},
	{"windows", "amd64"}, {"windows", "arm64"},
}

func verify(tag, sums string, paths []string) (map[string]asset, error) {
	expected := make(map[string]bool)
	for _, t := range targets {
		expected[releasefile.Name(tag, t.goos, t.arch)] = true
	}
	// Never use a checksum entry as a local path.
	files := make(map[string]string)
	for _, path := range paths {
		name := filepath.Base(path)
		if !expected[name] {
			return nil, fmt.Errorf("unsupported archive %q for %s", name, tag)
		}
		if _, ok := files[name]; ok {
			return nil, fmt.Errorf("duplicate archive %q", name)
		}
		files[name] = path
	}
	data, err := readFile(sums, releasefile.MaxChecksums)
	if err != nil {
		return nil, err
	}
	checksums, err := parseSums(string(data), expected)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", sums, err)
	}
	assets := make(map[string]asset)
	for _, t := range targets {
		name := releasefile.Name(tag, t.goos, t.arch)
		path, ok := files[name]
		if !ok {
			return nil, fmt.Errorf("missing archive %q", name)
		}
		sum, ok := checksums[name]
		if !ok {
			return nil, fmt.Errorf("missing checksum for %q", name)
		}
		if err := verifyArchive(path, sum, tag, t); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		assets[t.goos+"_"+t.arch] = asset{downloads + tag + "/" + name, sum}
	}
	return assets, nil
}

func parseSums(data string, expected map[string]bool) (map[string]string, error) {
	sums := make(map[string]string)
	seen := make(map[string]string)
	for line := range strings.SplitSeq(strings.TrimSuffix(data, "\n"), "\n") {
		sum, name, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "  ")
		if !ok || name == "" || len(sum) != sha256.Size*2 {
			return nil, fmt.Errorf("expected SHA-256, two spaces and an archive name on line %d", len(sums)+1)
		}
		if !expected[name] {
			return nil, fmt.Errorf("unsupported checksum entry %q", name)
		}
		if _, err := hex.DecodeString(sum); err != nil {
			return nil, fmt.Errorf("invalid SHA-256 for %q", name)
		}
		if _, ok := sums[name]; ok {
			return nil, fmt.Errorf("duplicate checksum entry for %q", name)
		}
		sum = strings.ToLower(sum)
		if other, ok := seen[sum]; ok {
			return nil, fmt.Errorf("duplicate SHA-256 for %q and %q", other, name)
		}
		sums[name] = sum
		seen[sum] = name
	}
	return sums, nil
}

func readFile(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return nil, fmt.Errorf("%s: expected a regular file of 1 to %d bytes", path, limit)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data := make([]byte, info.Size())
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, err
	}
	if _, err := f.Read(make([]byte, 1)); err != io.EOF {
		return nil, fmt.Errorf("%s: file changed during verification", path)
	}
	return data, nil
}

func verifyArchive(path, sum, tag string, t target) error {
	data, err := readFile(path, releasefile.MaxArchive)
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != sum {
		return errors.New("SHA-256 mismatch")
	}
	var binary []byte
	if t.goos == "windows" {
		binary, err = extractZip(data)
	} else {
		binary, err = releasefile.ExtractTar(context.Background(), data)
	}
	if err != nil {
		return err
	}
	if !bytes.Contains(binary, []byte(releasefile.Marker(tag, t.goos, t.arch))) {
		return fmt.Errorf("missing standalone marker for %s %s/%s", tag, t.goos, t.arch)
	}
	return nil
}

// The updater does not handle ZIPs. Read all four members through their CRC
// checks, without extracting any files to disk.
func extractZip(data []byte) ([]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	files := map[string]uint64{
		"lazydb.exe":          releasefile.MaxBinary,
		"README.md":           releasefile.MaxDocument,
		"LICENSE":             releasefile.MaxDocument,
		"config.example.json": releasefile.MaxDocument,
	}
	if len(z.File) != len(files) {
		return nil, releasefile.ErrArchive
	}
	var binary []byte
	for _, f := range z.File {
		if !f.Mode().IsRegular() || f.UncompressedSize64 == 0 || f.UncompressedSize64 > files[f.Name] {
			return nil, fmt.Errorf("invalid or duplicate ZIP entry %q", f.Name)
		}
		delete(files, f.Name)
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		content, err := io.ReadAll(io.LimitReader(r, int64(f.UncompressedSize64)+1))
		r.Close()
		if err != nil || uint64(len(content)) != f.UncompressedSize64 {
			return nil, fmt.Errorf("corrupt ZIP entry %q", f.Name)
		}
		if f.Name == "lazydb.exe" {
			binary = content
		}
	}
	return binary, nil
}
