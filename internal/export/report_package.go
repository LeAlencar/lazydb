package export

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"os"
	"path/filepath"

	"github.com/lealencar/lazydb/internal/chart"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
)

const (
	MaxPackageSections = 12
	MaxOverviewBytes   = 32 << 20
	PackageTiming      = "Sections run as separate read-only queries. They may reflect different points in time."
)

type PackageSection struct {
	ID, Name, SQL string
	Args          []any
	Limit         int
	Mask          Mask
	Metric        bool
	Chart         *chart.Spec
}

type PackageOptions struct {
	ZIP, Title string
	Theme      *ReportTheme
	Sections   []PackageSection
}

// Public identifiers and titles come from the layout. Keep template names,
// profile settings, bound values and local paths out of the inventory.
type PackageInventory struct {
	Version        int             `json:"version"`
	Complete       bool            `json:"complete"`
	SharedSnapshot bool            `json:"shared_snapshot"`
	ReadTiming     string          `json:"read_timing"`
	Sections       []PackageResult `json:"sections"`
	Overview       BundleFile      `json:"overview"`
}

type PackageResult struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	RowCount  int        `json:"row_count"`
	Truncated bool       `json:"truncated"`
	Metadata  Metadata   `json:"metadata"`
	File      BundleFile `json:"file"`
}

type PackageReceipt struct {
	PackageInventory
	ZIP       string `json:"zip"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
	Verified  bool   `json:"verified"`
}

// ReportPackage writes privately until every section, the overview and
// the inventory succeed. Retain rollback through private receipt emission.
func ReportPackage(ctx context.Context, b db.Backend, opts PackageOptions, emit func(PackageReceipt) error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ValidateDeliveryZIP(opts.ZIP); err != nil {
		return err
	}
	if len(opts.Sections) < 1 || len(opts.Sections) > MaxPackageSections {
		return errcode.InvalidInput.New("expected 1 to 12 package sections")
	}
	root, err := openDelivery(opts.ZIP)
	if err != nil {
		return errcode.Redact(err, "choose an existing local package directory without symbolic links")
	}
	defer root.Close()
	name := filepath.Base(opts.ZIP)
	if _, err := root.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return errcode.ExportConflict.New("choose a new ZIP destination")
		}
		return errcode.Redact(err, "cannot check the package destination")
	}
	out, err := createPrivate(root, ".lazydb-package-"+rand.Text()+".zip")
	if err != nil {
		return errcode.Redact(err, "cannot stage the package in the destination directory")
	}
	defer func() {
		if err != nil && out.discard() != nil {
			err = errcode.Redact(err, "package failed, check for a partial or replaced ZIP")
		}
	}()

	digest := &fileDigest{sum: sha256.New()}
	inventory, writeErr := opts.writePackage(ctx, b, io.MultiWriter(out, digest))
	closeErr := out.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return errcode.Redact(closeErr, "cannot finish the package ZIP")
	}
	receipt := PackageReceipt{PackageInventory: inventory, ZIP: opts.ZIP, SizeBytes: digest.Size, SHA256: hex.EncodeToString(digest.sum.Sum(nil))}
	if err := receipt.publish(ctx, out, name); err != nil {
		return err
	}
	receipt.Verified = true
	if err := emit(receipt); err != nil {
		return errcode.Redact(err, "cannot write the private package receipt")
	}
	return ctx.Err()
}

func (r PackageReceipt) publish(ctx context.Context, out *privateFile, name string) error {
	reader := deliveryReader{root: out.root, files: make(map[string]os.FileInfo)}
	file, _ := reader.open(out.path)
	if file == nil {
		return errcode.ExportUnverified.Wrap(errDeliveryChanged)
	}
	info := reader.files[out.path]
	match := os.SameFile(out.original, info) &&
		checkDigest(ctx, file, info.Size(), ManifestFile{Size: r.SizeBytes, SHA256: r.SHA256}) == "match"
	closeErr := file.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !match || closeErr != nil || !reader.unchanged() {
		return errcode.ExportUnverified.Wrap(errDeliveryChanged)
	}
	pending := PendingReport{Bytes: r.SizeBytes, files: []*privateFile{out}}
	if err := pending.Link(name); err != nil {
		if errors.Is(err, os.ErrExist) {
			return errcode.ExportConflict.New("package destination already exists")
		}
		return errcode.Redact(err, "cannot publish the package, check the directory and hard link support")
	}
	current, err := out.root.Lstat(name)
	if err != nil || !sameDeliveryFile(info, current) || !reader.unchanged() || pending.Discard() != nil {
		published := &privateFile{root: out.root, path: name, original: info}
		if published.discard() != nil {
			return errcode.ExportUnverified.New("check the destination for a partial or replaced package")
		}
		return errcode.ExportUnverified.Wrap(errDeliveryChanged)
	}
	out.path = name
	return ctx.Err()
}

// One bounded masked read feeds both representations. Keep just one
// section and the bounded HTML overview in memory. The bundle writer hashes
// exactly the uncompressed bytes copied into each entry.
func (o PackageOptions) writePackage(ctx context.Context, b db.Backend, dst io.Writer) (PackageInventory, error) {
	var overview bytes.Buffer
	remaining := int64(MaxOverviewBytes)
	page := bufio.NewWriter(budgetWriter{&overview, &remaining})
	panels := make([]DashboardSection, len(o.Sections))
	for i, s := range o.Sections {
		panels[i] = DashboardSection{Name: s.Name, Limit: s.Limit, Chart: s.Chart, Metric: s.Metric}
	}
	writeDashboardHeader(page, o.Title, panels, o.Theme)
	archive := zip.NewWriter(dst)
	inventory := PackageInventory{Version: 1, ReadTiming: PackageTiming}
	for i, s := range o.Sections {
		if err := ctx.Err(); err != nil {
			return PackageInventory{}, err
		}
		result, err := s.write(ctx, b, archive, page, i+1, panels[i], o.Theme)
		if err != nil {
			return PackageInventory{}, fmt.Errorf("section %d: %w", i+1, err)
		}
		inventory.Sections = append(inventory.Sections, result)
	}
	if o.Theme != nil && o.Theme.footer != "" {
		fmt.Fprintf(page, "<footer dir=\"auto\">%s</footer>\n", template.HTMLEscapeString(o.Theme.footer))
	}
	page.WriteString("</main>\n</body>\n</html>\n")
	if err := page.Flush(); err != nil {
		return PackageInventory{}, err
	}
	var err error
	inventory.Overview, err = addBundleFile(ctx, archive, "overview.html", "html", &overview)
	if err != nil {
		return PackageInventory{}, errcode.Redact(err, "cannot add the overview to the package")
	}
	inventory.Complete = true
	entry, err := bundleEntry(archive, "inventory.json")
	if err != nil || json.NewEncoder(entry).Encode(inventory) != nil || archive.Close() != nil {
		return PackageInventory{}, errors.New("cannot finish the package inventory or ZIP")
	}
	return inventory, ctx.Err()
}

func (s PackageSection) write(ctx context.Context, b db.Backend, archive *zip.Writer, page *bufio.Writer, index int, panel DashboardSection, theme *ReportTheme) (PackageResult, error) {
	data, err := ReadBounded(ctx, b, s.SQL, s.Limit, s.Mask, s.Args...)
	if err != nil {
		return PackageResult{}, errcode.Redact(err, "check the saved read-only query, masks and result limits")
	}
	meta := Metadata{Scope: queryResult, Limit: s.Limit, OutputTruncated: data.Truncated}
	if _, err := meta.resolveMask(s.Mask, data.Columns); err != nil {
		return PackageResult{}, err
	}
	var summary Summary
	summary.finishMetadata(meta)
	if err := summary.Metadata.requireComplete(); err != nil {
		return PackageResult{}, err
	}
	if _, err := panel.writePanel(ctx, page, index, data, theme); err != nil {
		return PackageResult{}, errcode.Redact(err, "check the metric shape or chart columns and values")
	}
	if err := page.Flush(); err != nil {
		return PackageResult{}, err
	}
	var csv bytes.Buffer
	w := bufio.NewWriter(&csv)
	writeCSV(w, data, true)
	if err := w.Flush(); err != nil {
		return PackageResult{}, err
	}
	file, err := addBundleFile(ctx, archive, fmt.Sprintf("section-%02d.csv", index), "csv", &csv)
	if err != nil {
		return PackageResult{}, errcode.Redact(err, "cannot add the CSV to the package")
	}
	return PackageResult{ID: s.ID, Name: s.Name, RowCount: len(data.Rows), Metadata: *summary.Metadata, File: file}, nil
}
