package export

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxManifestBytes = 1 << 20

// Manifest is the entire v1 wire format. Only the leaf names, encoded
// bytes and positional metadata belong here, never a CLI receipt or schema.
type Manifest struct {
	Version       int            `json:"version"`
	RowCount      int            `json:"row_count"`
	ColumnCount   int            `json:"column_count"`
	Completeness  string         `json:"completeness"`
	MaskedColumns []int          `json:"masked_columns"`
	Files         []ManifestFile `json:"files"`
}

type ManifestFile struct {
	Name   string `json:"name"`
	Format string `json:"format"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

var (
	errManifestPaths   = errors.New("choose distinct local filenames for --manifest and all report files in one directory, without .. or links")
	errDeliveryChanged = errors.New("delivery file or directory changed during the operation")
)

// Names have the same meaning on either side of a transfer. Reject path
// separators, drive/stream syntax and names that alias on common filesystems.
func validDeliveryName(name string, others []string) bool {
	if len(name) > 255 || !utf8.ValidString(name) || !filepath.IsLocal(name) || strings.HasPrefix(name, "-") ||
		strings.TrimSpace(name) != name || strings.HasSuffix(name, ".") ||
		strings.ContainsAny(name, `/\:*?"<>|`) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	for _, other := range others {
		if strings.EqualFold(name, other) {
			return false
		}
	}
	return true
}

// Do not clean a link/.. into a different destination. Dry runs use the
// same lexical validation without touching any destination.
func deliveryDir(dir string) (string, error) {
	if !utf8.ValidString(dir) || strings.ContainsRune(dir, 0) || strings.HasPrefix(filepath.ToSlash(dir), "//") ||
		strings.Contains(dir, "://") || strings.Contains("/"+filepath.ToSlash(dir)+"/", "/../") {
		return "", errManifestPaths
	}
	return filepath.Abs(dir)
}

// ValidateManifestPaths also supports a planned directory export before
// the report's random output names have been generated.
func (o Options) ValidateManifestPaths(outputDir string) error {
	dir, name := filepath.Split(o.Manifest)
	base, err := deliveryDir(dir)
	if err != nil || !validDeliveryName(name, nil) {
		return errManifestPaths
	}
	if outputDir != "" {
		if dst, err := deliveryDir(outputDir); err != nil || dst != base {
			return errManifestPaths
		}
	}
	names := []string{name}
	for _, path := range []string{o.CSV, o.PDF, o.HTML, o.XLSX, o.Parquet} {
		if path == "" {
			continue
		}
		dir, name := filepath.Split(path)
		if dst, err := deliveryDir(dir); err != nil || dst != base || !validDeliveryName(name, names) {
			return errManifestPaths
		}
		names = append(names, name)
	}
	return nil
}

// Keep all opens and rollback relative to a pinned directory. Check the
// pathname again before reporting success in case the directory was moved.
func openDelivery(path string) (*os.Root, error) {
	dir, name := filepath.Split(path)
	if !validDeliveryName(name, nil) {
		return nil, errManifestPaths
	}
	return OpenDeliveryDirectory(dir)
}

// OpenDeliveryDirectory pins a local directory without following links,
// including when a batch needs to create private subdirectories first.
func OpenDeliveryDirectory(dir string) (*os.Root, error) {
	dir, err := deliveryDir(dir)
	if err != nil {
		return nil, errManifestPaths
	}
	info, err := deliveryDirectoryInfo(dir)
	if err != nil {
		return nil, errManifestPaths
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errors.New("cannot open delivery directory")
	}
	if opened, err := root.Stat("."); err != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, errDeliveryChanged
	}
	return root, nil
}

func deliveryDirectoryInfo(dir string) (os.FileInfo, error) {
	// Lstat on just the leaf would accept a link in an earlier component.
	for parent := filepath.Dir(dir); parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
		if info, err := os.Lstat(parent); err != nil || !info.IsDir() {
			return nil, errManifestPaths
		}
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return nil, errManifestPaths
	}
	return info, nil
}

func sameDirectory(root *os.Root) bool {
	opened, err := root.Stat(".")
	current, statErr := deliveryDirectoryInfo(root.Name())
	return err == nil && statErr == nil && os.SameFile(opened, current)
}

type manifestWriter struct {
	file     *privateFile
	digests  []*fileDigest
	declared Manifest
}

type fileDigest struct {
	ManifestFile
	sum hash.Hash
}

func newManifestWriter(opts Options) (*manifestWriter, error) {
	if err := opts.ValidateManifestPaths(""); err != nil {
		return nil, err
	}
	if opts.stage != nil {
		// Deliver owns the pinned directory through verification and cleanup.
		file, err := createPrivate(opts.stage.root, opts.Manifest)
		if err != nil {
			return nil, err
		}
		return &manifestWriter{file: file}, nil
	}
	root, err := openDelivery(opts.Manifest)
	if err != nil {
		return nil, err
	}
	file, err := createPrivate(root, filepath.Base(opts.Manifest))
	if err != nil {
		root.Close()
		return nil, err
	}
	return &manifestWriter{file: file}, nil
}

// Hash exactly what the encoders wrote, including compression and footers.
// Reopening a path later could bless bytes supplied by a replacement.
func (w *manifestWriter) writer(f *privateFile, format string) io.Writer {
	d := &fileDigest{ManifestFile: ManifestFile{Name: f.path, Format: format}, sum: sha256.New()}
	w.digests = append(w.digests, d)
	return io.MultiWriter(f, d)
}

func (d *fileDigest) Write(p []byte) (int, error) {
	d.Size += int64(len(p))
	return d.sum.Write(p)
}

func (w *manifestWriter) unchanged(files []*privateFile, size int64) bool {
	matches := func(f *privateFile, size int64) bool {
		info, err := f.root.Lstat(f.path)
		return err == nil && os.SameFile(f.original, info) && info.Size() == size
	}
	for i, file := range files {
		if !matches(file, w.digests[i].Size) {
			return false
		}
	}
	return matches(w.file, size) && sameDirectory(w.file.root)
}

// The exclusively reserved manifest stays empty until all report files
// close successfully. The caller rolls back the entire set on any error.
func (w *manifestWriter) finish(ctx context.Context, s Summary, columns int, files []*privateFile, prior error) error {
	if err := errors.Join(prior, ctx.Err()); err != nil {
		return errors.Join(err, w.file.Close())
	}
	if s.Metadata == nil || columns == 0 {
		return errors.Join(errors.New("missing report metadata"), w.file.Close())
	}
	m := Manifest{Version: 1, RowCount: s.RowCount, ColumnCount: columns,
		Completeness: s.Metadata.Completeness, MaskedColumns: s.Metadata.MaskedColumns}
	for _, d := range w.digests {
		d.SHA256 = hex.EncodeToString(d.sum.Sum(nil))
		m.Files = append(m.Files, d.ManifestFile)
	}
	raw, err := json.Marshal(m)
	raw = append(raw, '\n')
	if err != nil || len(raw) > maxManifestBytes {
		err = errors.New("cannot encode delivery manifest within 1 MiB")
	} else if !w.unchanged(files, 0) {
		err = errDeliveryChanged
	} else if err = ctx.Err(); err == nil {
		_, err = w.file.Write(raw)
	}
	if err = errors.Join(err, w.file.Close()); err == nil && !w.unchanged(files, int64(len(raw))) {
		return errDeliveryChanged
	}
	w.declared = m
	return err
}
