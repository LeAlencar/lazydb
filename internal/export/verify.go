package export

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Verification separates observations about local files from assertions
// made at export time. No report format or cell is interpreted here.
type Verification struct {
	OK           bool      `json:"ok"`
	Declared     Manifest  `json:"declared"`
	Observed     Integrity `json:"observed"`
	MissingMasks []int     `json:"missing_masks"`
}

type Integrity struct {
	OK         bool        `json:"ok"`
	Files      []FileCheck `json:"files"`
	ExtraFiles int         `json:"extra_files"`
}

type FileCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

var errInvalidManifest = errors.New("expected an unmodified version 1 delivery manifest up to 1 MiB")

// Only accept a complete writer encoding. Re-encoding also detects missing,
// duplicate, case-folded and unknown fields, null scalars and trailing data.
func readManifest(f *os.File, name string) (Manifest, error) {
	raw, err := io.ReadAll(io.LimitReader(f, maxManifestBytes+1))
	var m Manifest
	if err != nil || len(raw) > maxManifestBytes || json.Unmarshal(raw, &m) != nil ||
		m.Version != 1 || m.RowCount < 0 || m.ColumnCount < 1 || m.MaskedColumns == nil ||
		len(m.Files) < 1 || len(m.Files) > 5 ||
		(m.Completeness != "complete" && m.Completeness != "incomplete" && m.Completeness != "unknown") {
		return Manifest{}, errInvalidManifest
	}
	canonical, err := json.Marshal(m)
	if err != nil || !bytes.Equal(raw, append(canonical, '\n')) {
		return Manifest{}, errInvalidManifest
	}
	for i, col := range m.MaskedColumns {
		if col < 0 || col >= m.ColumnCount || i > 0 && col <= m.MaskedColumns[i-1] {
			return Manifest{}, errInvalidManifest
		}
	}
	names := []string{name}
	formats := map[string]bool{"csv": true, "pdf": true, "html": true, "xlsx": true, "parquet": true}
	for _, file := range m.Files {
		if !formats[file.Format] || !validDeliveryName(file.Name, names) || file.Size <= 0 ||
			len(file.SHA256) != sha256.Size*2 || strings.Trim(file.SHA256, "0123456789abcdef") != "" {
			return Manifest{}, errInvalidManifest
		}
		names = append(names, file.Name)
		delete(formats, file.Format)
	}
	return m, nil
}

// Keep at most six handles open until the last check. A rename or a link to
// another declared file must never satisfy a second independent entry.
type deliveryReader struct {
	root  *os.Root
	files map[string]os.FileInfo
}

func (r deliveryReader) open(name string) (*os.File, string) {
	info, err := r.root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "missing"
	}
	if err != nil {
		return nil, "unreadable"
	}
	if !info.Mode().IsRegular() {
		return nil, "unsafe"
	}
	for _, other := range r.files {
		if os.SameFile(info, other) {
			return nil, "unsafe"
		}
	}
	f, err := r.root.OpenFile(name, deliveryReadFlags, 0)
	if err != nil {
		return nil, "unreadable"
	}
	opened, err := f.Stat()
	if err != nil || !sameDeliveryFile(info, opened) {
		f.Close()
		return nil, "changed"
	}
	r.files[name] = opened
	return f, ""
}

func sameDeliveryFile(before, after os.FileInfo) bool {
	return os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

func (r deliveryReader) unchanged() bool {
	for name, opened := range r.files {
		info, err := r.root.Lstat(name)
		if err != nil || !sameDeliveryFile(opened, info) {
			return false
		}
	}
	return sameDirectory(r.root)
}

// Compare sizes first and cap the read at the original length even if the
// file grows continuously. Cancellation is checked between bounded reads.
func checkDigest(ctx context.Context, f *os.File, size int64, want ManifestFile) string {
	if size != want.Size {
		return "changed"
	}
	sum := sha256.New()
	var buf [64 << 10]byte
	for size > 0 {
		if ctx.Err() != nil {
			return "unreadable"
		}
		n, err := io.ReadFull(f, buf[:min(size, int64(len(buf)))])
		if err != nil {
			return "unreadable"
		}
		sum.Write(buf[:n])
		size -= int64(n)
	}
	if hex.EncodeToString(sum.Sum(nil)) != want.SHA256 {
		return "changed"
	}
	return "match"
}

// Count other entries without opening them, descending into directories or
// disclosing unrelated names. With an explicit list only that list counts.
func extraFiles(ctx context.Context, root *os.Root, manifest string, files []ManifestFile, names []string) (int, error) {
	known := map[string]bool{manifest: true}
	for _, file := range files {
		known[file.Name] = true
	}
	count := 0
	visit := func(batch []string) {
		for _, name := range batch {
			if !known[name] {
				count++
			}
		}
	}
	if len(names) != 0 {
		visit(names)
		return count, nil
	}
	dir, err := root.Open(".")
	if err != nil {
		return 0, errors.New("cannot open delivery directory")
	}
	defer dir.Close()
	for ctx.Err() == nil {
		batch, err := dir.Readdirnames(64)
		visit(batch)
		if err == io.EOF {
			return count, nil
		}
		if err != nil {
			return 0, errors.New("cannot list delivery directory")
		}
	}
	return 0, ctx.Err()
}

// ValidateDeliverySelection checks the explicit delivery set without
// inspecting any files. The manifest itself is never a report entry.
func ValidateDeliverySelection(path string, names []string) error {
	dir, manifest := filepath.Split(path)
	if _, err := deliveryDir(dir); err != nil || !validDeliveryName(manifest, nil) {
		return errManifestPaths
	}
	seen := []string{manifest}
	for _, name := range names {
		if !validDeliveryName(name, seen) {
			return errManifestPaths
		}
		seen = append(seen, name)
	}
	return nil
}

// VerifyManifest checks local bytes against a trusted manifest. An empty
// selection means the entire directory, excluding only the manifest.
func VerifyManifest(ctx context.Context, path string, names []string, required []int) (Verification, error) {
	if err := ctx.Err(); err != nil {
		return Verification{}, err
	}
	if err := ValidateDeliverySelection(path, names); err != nil {
		return Verification{}, err
	}
	root, err := openDelivery(path)
	if err != nil {
		return Verification{}, err
	}
	defer root.Close()
	reader := deliveryReader{root: root, files: make(map[string]os.FileInfo)}
	name := filepath.Base(path)
	f, status := reader.open(name)
	if f == nil {
		return Verification{}, errors.New("delivery manifest is " + status)
	}
	defer f.Close()
	m, err := readManifest(f, name)
	if err != nil {
		return Verification{}, err
	}
	result := Verification{Declared: m, MissingMasks: []int{}}
	for _, col := range required {
		if _, found := slices.BinarySearch(m.MaskedColumns, col); !found {
			result.MissingMasks = append(result.MissingMasks, col)
		}
	}
	observed := &result.Observed
	observed.OK = true
	for _, entry := range m.Files {
		if err := ctx.Err(); err != nil {
			return Verification{}, err
		}
		status := "not_selected"
		if len(names) == 0 || slices.Contains(names, entry.Name) {
			file, state := reader.open(entry.Name)
			status = state
			if file != nil {
				defer file.Close()
				status = checkDigest(ctx, file, reader.files[entry.Name].Size(), entry)
			}
		}
		observed.Files = append(observed.Files, FileCheck{Name: entry.Name, Status: status})
		observed.OK = observed.OK && status == "match"
	}
	observed.ExtraFiles, err = extraFiles(ctx, root, name, m.Files, names)
	if err != nil {
		return Verification{}, err
	}
	if !reader.unchanged() {
		return Verification{}, errDeliveryChanged
	}
	if err := ctx.Err(); err != nil {
		return Verification{}, err
	}
	observed.OK = observed.OK && observed.ExtraFiles == 0
	result.OK = observed.OK && m.Completeness == "complete" && len(result.MissingMasks) == 0
	return result, nil
}
