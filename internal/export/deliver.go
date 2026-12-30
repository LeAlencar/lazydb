package export

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lealencar/lazydb/internal/contract"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/rowdata"
)

const DeliveryTiming = "One extra independent read for the previous period comes first. The current read supplies both the comparison and the export. Data can change between reads."

type DeliveryOptions struct {
	ZIP           string
	Formats       []string
	RequiredMasks []int
	CheckQuality  func(int, Metadata) QualityViolation
	Review        func(DeliveryReview) error
	Report        Options
	PreviousArgs  []any
	Keys, Values  []string
}

// DeliveryReceipt extends the public inventory with private local details.
// QualityViolation carries only a fixed rule identifier across the
// cleanup boundary. The empty value means all requested checks passed.
type QualityViolation string

func (q QualityViolation) Error() string { return "delivery quality check failed " + string(q) }

// DeliveryReceipt extends the public inventory only on private stdout.
type DeliveryReceipt struct {
	BundleInventory
	ZIP        string                    `json:"zip"`
	SizeBytes  int64                     `json:"size_bytes"`
	SHA256     string                    `json:"sha256"`
	Verified   bool                      `json:"verified"`
	ReadTiming string                    `json:"read_timing,omitempty"`
	Comparison *rowdata.PeriodComparison `json:"comparison,omitempty"`
}

type deliveryStage struct {
	root     *os.Root
	pending  PendingReport
	declared Manifest
}

// Comparison diagnostics contain only positions and fixed labels. Extract
// them separately because a joined cleanup error can include a local path.
type deliveryComparisonError struct{ error }

var errMissingDeliveryMask = errcode.ExportUnverified.New("a required --require-mask position was not masked")

// ValidateDeliveryZIP is lexical only, including during offline planning.
func ValidateDeliveryZIP(path string) error {
	volume := filepath.VolumeName(path)
	local := filepath.ToSlash(path[len(volume):])
	if !strings.EqualFold(filepath.Ext(path), ".zip") || strings.ContainsAny(local, ":\\") ||
		volume != "" && (len(volume) != 2 || !filepath.IsAbs(path)) || ValidateDeliverySelection(path, nil) != nil {
		return errcode.InvalidInput.New("choose a local --zip NEW.zip without parent traversal or symbolic links")
	}
	return nil
}

// Deliver reserves the destination before reading unless review defers
// publication until confirmation. All temporary names are
// private siblings under the same pinned root, removed by original identity.
func Deliver(ctx context.Context, b db.Backend, sql string, d DeliveryOptions, emit func(DeliveryReceipt) error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ValidateDeliveryZIP(d.ZIP); err != nil {
		return err
	}
	root, err := openDelivery(d.ZIP)
	if err != nil {
		return errcode.Redact(err, "choose an existing local ZIP directory without symbolic links")
	}
	defer root.Close()
	return deliver(ctx, b, sql, d, root, emit)
}

// DeliverFiles uses a dedicated, pinned directory for one batch target.
// Reserve the private receipt alongside the ZIP before running the query.
// Roll back both files on failure without removing replacements.
func DeliverFiles(ctx context.Context, b db.Backend, sql string, d DeliveryOptions, root *os.Root) (receipt DeliveryReceipt, err error) {
	if err := ctx.Err(); err != nil {
		return DeliveryReceipt{}, err
	}
	if !sameDirectory(root) {
		return DeliveryReceipt{}, errcode.ExportUnverified.Wrap(errDeliveryChanged)
	}
	d.ZIP = filepath.Join(root.Name(), "report.zip")
	file, err := createPrivate(root, "receipt.json")
	if err != nil {
		return DeliveryReceipt{}, errcode.Redact(err, "cannot reserve the private delivery receipt")
	}
	closed := false
	defer func() {
		if err != nil {
			if !closed {
				file.Close()
			}
			if file.discard() != nil {
				err = errcode.Redact(err, "delivery failed, check for a partial or replaced receipt")
			}
		}
	}()
	err = deliver(ctx, b, sql, d, root, func(r DeliveryReceipt) error {
		data, err := json.Marshal(r)
		if err != nil {
			return err
		}
		n, writeErr := file.Write(append(data, '\n'))
		closeErr := file.Close()
		closed = true
		if err := errors.Join(writeErr, closeErr); err != nil {
			return err
		}
		current, err := root.Lstat(file.path)
		if err != nil || !os.SameFile(file.original, current) || current.Size() != int64(n) || !sameDirectory(root) {
			return errcode.ExportUnverified.Wrap(errDeliveryChanged)
		}
		receipt = r
		return nil
	})
	if err != nil {
		return DeliveryReceipt{}, err
	}
	return receipt, nil
}

func deliver(ctx context.Context, b db.Backend, sql string, d DeliveryOptions, root *os.Root, emit func(DeliveryReceipt) error) (err error) {
	name := filepath.Base(d.ZIP)
	if d.Review != nil {
		if err := checkReviewDestination(root, name); err != nil {
			return err
		}
		name = ".lazydb-review-" + rand.Text() + ".zip"
	}
	out, err := createPrivate(root, name)
	if err != nil {
		return errcode.Redact(err, "cannot create the ZIP, choose a new file in a writable directory")
	}
	defer func() {
		if err != nil && out.discard() != nil {
			err = errcode.Redact(err, "delivery failed, check the destination for a partial or replaced ZIP")
		}
	}()

	stage := deliveryStage{root: root}
	receipt, writeErr := stage.prepare(ctx, b, sql, d, out)
	if err = errors.Join(writeErr, out.Close(), stage.pending.Discard(), ctx.Err()); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if v, ok := errors.AsType[*contract.Violation](err); ok {
			return v
		}
		if v, ok := errors.AsType[QualityViolation](err); ok {
			return errcode.InvalidInput.Wrap(v)
		}
		if e, ok := errors.AsType[deliveryComparisonError](err); ok {
			return errcode.InvalidInput.Wrap(e.error)
		}
		switch {
		case errors.Is(err, ErrIncomplete):
			return ErrIncomplete
		case errors.Is(err, errDeliveryChanged), errors.Is(err, errInvalidManifest):
			return errcode.ExportUnverified.New("delivery files changed or the export manifest did not match")
		case errors.Is(err, errMissingDeliveryMask):
			return errMissingDeliveryMask
		}
		return errcode.Redact(err, "could not finish delivery, check the read-only SQL, masks, size limits and local files")
	}
	// Check the closed ZIP against the exact compressed stream too. A
	// concurrent replacement or in-place edit must not receive a receipt.
	reader := deliveryReader{root: root, files: make(map[string]os.FileInfo)}
	file, _ := reader.open(out.path)
	if file == nil {
		return errcode.ExportUnverified.Wrap(errDeliveryChanged)
	}
	info := reader.files[out.path]
	match := os.SameFile(out.original, info) &&
		checkDigest(ctx, file, info.Size(), ManifestFile{Size: receipt.SizeBytes, SHA256: receipt.SHA256}) == "match"
	var reviewErr error
	if d.Review != nil && match {
		reviewErr = reviewArchive(ctx, reader, file, out, receipt, stage.declared.ColumnCount, d.Review)
	}
	closeErr := file.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	if reviewErr != nil {
		return reviewErr
	}
	if !match || closeErr != nil || !reader.unchanged() {
		return errcode.ExportUnverified.Wrap(errDeliveryChanged)
	}
	receipt.Verified = true
	if err := emit(receipt); err != nil {
		return errcode.Redact(err, "cannot write the private delivery receipt")
	}
	return ctx.Err()
}

func (s *deliveryStage) prepare(ctx context.Context, b db.Backend, sql string, d DeliveryOptions, out io.Writer) (DeliveryReceipt, error) {
	base := ".lazydb-" + rand.Text()
	o := Options{
		Manifest: base + ".json", stage: s, RequireComplete: true, Args: d.Report.Args,
		Mask: d.Report.Mask, Limit: d.Report.Limit, Title: d.Report.Title,
		Theme: d.Report.Theme, Contract: d.Report.Contract, Progress: d.Report.Progress,
	}
	paths := map[string]*string{"csv": &o.CSV, "pdf": &o.PDF, "html": &o.HTML, "xlsx": &o.XLSX, "parquet": &o.Parquet}
	for _, format := range d.Formats {
		path := paths[format]
		if path == nil || *path != "" {
			return DeliveryReceipt{}, errcode.InvalidInput.New("choose distinct report formats")
		}
		*path = base + "." + format
	}
	receipt := DeliveryReceipt{ZIP: d.ZIP}
	var result Summary
	var err error
	if d.PreviousArgs == nil {
		result, err = Report(ctx, b, sql, o)
	} else {
		receipt.ReadTiming = DeliveryTiming
		result, err = writeReport(ctx, o, Metadata{Scope: queryResult}, func(consume func(*db.QueryResult) error) (bool, error) {
			var periods [2]*db.QueryResult
			for i, args := range [][]any{d.PreviousArgs, o.Args} {
				data, err := ReadBounded(ctx, b, sql, o.Limit, Mask{}, args...)
				if err != nil {
					return false, errcode.Redact(err, "cannot read report period")
				}
				if data.Truncated {
					return true, ErrIncomplete
				}
				periods[i] = data
			}
			hidden, err := o.Mask.Match(periods[1].Columns)
			if err != nil {
				return false, err
			}
			receipt.Comparison, err = rowdata.ComparePeriods(ctx, periods[0], periods[1], d.Keys, d.Values, hidden)
			if err != nil {
				return false, deliveryComparisonError{err}
			}
			return false, consume(periods[1])
		})
	}
	if err != nil {
		return DeliveryReceipt{}, err
	}
	receipt.BundleInventory = BundleInventory{Version: 1, RowCount: result.RowCount, Metadata: *result.Metadata}
	digest := &fileDigest{sum: sha256.New()}
	err = s.pack(ctx, io.MultiWriter(out, digest), &receipt, d)
	receipt.SizeBytes, receipt.SHA256 = digest.Size, hex.EncodeToString(digest.sum.Sum(nil))
	return receipt, err
}

// Verify and package in one pass. Parse the on-disk manifest strictly, pin
// it to the writer's declaration, then compare the hashes computed by the
// ZIP entry writers themselves. No verified path is reopened for copying.
func (s *deliveryStage) pack(ctx context.Context, out io.Writer, receipt *DeliveryReceipt, d DeliveryOptions) error {
	r := deliveryReader{root: s.root, files: make(map[string]os.FileInfo)}
	files := s.pending.files
	want := s.declared
	if len(files) != len(want.Files)+1 || want.Completeness != "complete" || receipt.Metadata.Completeness != "complete" ||
		want.RowCount != receipt.RowCount || !slices.Equal(want.MaskedColumns, receipt.Metadata.MaskedColumns) {
		return errInvalidManifest
	}
	for _, col := range d.RequiredMasks {
		if !slices.Contains(want.MaskedColumns, col) {
			return errMissingDeliveryMask
		}
	}
	if d.CheckQuality != nil {
		if failed := d.CheckQuality(receipt.RowCount, receipt.Metadata); failed != "" {
			return failed
		}
	}
	var inputs []bundleInput
	for i, original := range files {
		f, _ := r.open(original.path)
		if f == nil {
			return errDeliveryChanged
		}
		defer f.Close()
		info := r.files[original.path]
		if !os.SameFile(info, original.original) {
			return errDeliveryChanged
		}
		if i == len(want.Files) {
			m, err := readManifest(f, original.path)
			if err != nil || m.RowCount != want.RowCount || m.ColumnCount != want.ColumnCount || m.Completeness != want.Completeness ||
				!slices.Equal(m.MaskedColumns, want.MaskedColumns) || !slices.Equal(m.Files, want.Files) {
				return errInvalidManifest
			}
			break
		}
		entry := want.Files[i]
		if original.path != entry.Name || info.Size() != entry.Size {
			return errDeliveryChanged
		}
		inputs = append(inputs, bundleInput{f, info, entry.Format})
	}
	if err := receipt.write(ctx, out, inputs, receipt.ComparisonText()); err != nil {
		return err
	}
	for i, copied := range receipt.Files {
		entry := want.Files[i]
		if copied.Format != entry.Format || copied.SizeBytes != entry.Size || copied.SHA256 != entry.SHA256 {
			return errDeliveryChanged
		}
	}
	if !r.unchanged() {
		return errDeliveryChanged
	}
	return ctx.Err()
}

func (r DeliveryReceipt) ComparisonText() string {
	c := r.Comparison
	if c == nil {
		return ""
	}
	var text strings.Builder
	fmt.Fprintf(&text, "\nPrevious period comparison\n--------------------------\n%s\n", r.ReadTiming)
	fmt.Fprintf(&text, "Previous %s, current %s. %d added, %d removed, %d changed, %d unchanged.\n",
		db.RowCountLabel(c.BeforeRowCount), db.RowCountLabel(c.AfterRowCount), c.AddedCount, c.RemovedCount, c.ChangedCount, c.UnchangedCount)
	number := func(n *string) string {
		if n == nil {
			return "unknown"
		}
		return *n
	}
	for _, total := range c.Totals {
		fmt.Fprintf(&text, "%q: previous %s, current %s, change %s, percentage change %s",
			total.Column, number(total.Before), number(total.After), number(total.Difference), number(total.PercentageChange))
		if total.UndefinedReason != "" {
			fmt.Fprintf(&text, " (%s)", strings.ReplaceAll(total.UndefinedReason, "_", " "))
		}
		text.WriteByte('\n')
	}
	return text.String()
}
