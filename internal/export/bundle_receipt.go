package export

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/errcode"
)

const MaxBundleReceiptBytes = 1 << 20

var errBundleReceipt = errcode.InvalidInput.New("expected one valid JSON file receipt with consistent export metadata (maximum 1 MiB)")

// A report receipt contains private paths and no content digests. Use it for
// exact membership and export metadata only. Never open a path from the JSON.
func readBundleReceipt(file *os.File) (Summary, error) {
	raw, err := io.ReadAll(io.LimitReader(file, MaxBundleReceiptBytes+1))
	if err != nil {
		return Summary{}, errcode.Redact(err, "cannot read the report receipt")
	}
	var s Summary
	// A receipt may also name a private verification manifest. Only
	// explicitly selected exports in Files can be opened or delivered.
	var manifest *string
	var metadata json.RawMessage
	var m Metadata
	var masked []*int // null must not silently turn into column zero
	if len(raw) > MaxBundleReceiptBytes || !utf8.Valid(raw) || !json.Valid(raw) {
		return Summary{}, errBundleReceipt
	}
	if !bundleFields(raw, map[string]any{
		"row_count": &s.RowCount, "truncated": &s.Truncated, "files": &s.Files, "metadata": &metadata,
		"manifest": &manifest,
	}, "manifest") || !bundleFields(metadata, map[string]any{
		"scope": &m.Scope, "completeness": &m.Completeness, "masked_columns": &masked,
		"limit": &m.Limit, "output_truncated": &m.OutputTruncated,
		"input_truncated": &m.InputTruncated, "max_bytes": &m.MaxBytes,
	}, "input_truncated", "max_bytes") {
		return Summary{}, errBundleReceipt
	}
	if s.RowCount < 0 || len(s.Files) == 0 || len(s.Files) > 5 ||
		m.Scope != queryResult && m.Scope != suppliedRows || m.Scope == queryResult && m.InputTruncated != nil ||
		m.MaxBytes < 0 || m.Limit < 0 || m.Limit > 0 && s.RowCount > m.Limit ||
		m.OutputTruncated && (m.Limit == 0 || s.RowCount != m.Limit) {
		return Summary{}, errBundleReceipt
	}
	// The manifest is a distinct sibling of every report. Exclude its
	// filename even when a malformed receipt also lists it as an export.
	if manifest != nil {
		_, name := filepath.Split(*manifest)
		if !validDeliveryName(name, nil) || slices.ContainsFunc(s.Files, func(path string) bool {
			return strings.EqualFold(filepath.Base(path), name)
		}) {
			return Summary{}, errBundleReceipt
		}
	}
	for i, path := range s.Files {
		if path == "" || slices.Contains(s.Files[:i], path) {
			return Summary{}, errBundleReceipt
		}
	}
	m.MaskedColumns = make([]int, len(masked))
	for i, col := range masked {
		if col == nil || *col < 0 || i > 0 && *col <= m.MaskedColumns[i-1] {
			return Summary{}, errBundleReceipt
		}
		m.MaskedColumns[i] = *col
	}
	// Apply the same truncation rules as the writer, including render's
	// distinction between a missing producer flag and an explicit false.
	truncated := s.Truncated
	s.finishMetadata(m)
	if s.Truncated != truncated || s.Metadata.Completeness != m.Completeness {
		return Summary{}, errBundleReceipt
	}
	return s, nil
}

// Require exact, unique keys in any order and reject missing or null
// values. encoding/json alone accepts case aliases and last-key-wins.
func bundleFields(raw []byte, fields map[string]any, optional ...string) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		var value json.RawMessage
		if err != nil || !ok || fields[name] == nil || d.Decode(&value) != nil ||
			bytes.Equal(value, []byte("null")) || json.Unmarshal(value, fields[name]) != nil {
			return false
		}
		delete(fields, name)
	}
	for _, name := range optional {
		delete(fields, name)
	}
	return len(fields) == 0
}

// Walk the explicitly supplied directory one component at a time. Pin each
// directory before descending, including the destination used for cleanup.
func bundleDir(path string) (*os.Root, error) {
	invalid := errcode.InvalidInput.New("use local paths without parent traversal or symbolic links")
	volume := filepath.VolumeName(path)
	slash := filepath.ToSlash(path[len(volume):])
	parts := strings.Split(slash, "/")
	if !utf8.ValidString(path) || path == "" || path == "-" || strings.HasPrefix(path, "--") ||
		strings.HasPrefix(slash, "//") || volume != "" && (len(volume) != 2 || !filepath.IsAbs(path)) ||
		strings.ContainsAny(slash, ":\\\x00") || strings.HasSuffix(slash, "/") ||
		slices.Contains(parts, "..") {
		return nil, invalid
	}
	dir := "."
	if strings.HasPrefix(slash, "/") {
		dir = volume + string(filepath.Separator)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errcode.Redact(err, "cannot open the local directory")
	}
	for _, part := range parts[:len(parts)-1] {
		if part == "." || part == "" {
			continue
		}
		info, err := root.Lstat(part)
		if err != nil || !info.IsDir() {
			root.Close()
			return nil, errcode.InvalidInput.New("expected an existing local directory without symbolic links")
		}
		next, err := root.OpenRoot(part)
		root.Close()
		if err != nil {
			return nil, errcode.Redact(err, "cannot open the local directory")
		}
		opened, err := next.Stat(".")
		if err != nil || !os.SameFile(info, opened) {
			next.Close()
			return nil, invalid
		}
		root = next
	}
	return root, nil
}

func openBundleInput(path string) (*os.File, os.FileInfo, error) {
	root, err := bundleDir(path)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	name := filepath.Base(path)
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil, errcode.InvalidInput.New("expected an existing regular file without symbolic links")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, nil, errcode.Redact(err, "cannot open the local file")
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		f.Close()
		return nil, nil, errcode.InvalidInput.New("file changed while opening")
	}
	return f, opened, nil
}
