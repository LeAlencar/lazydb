package export

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/lealencar/lazydb/internal/errcode"
)

// DeliveryReview is private to the operator. Excerpts are arbitrary bytes,
// including terminal controls, and must be escaped before display.
type DeliveryReview struct {
	RowCount, ColumnCount int
	MaskedColumns         []int
	Files                 []ReviewedFile
	SizeBytes             int64
	SHA256                string
}

type ReviewedFile struct {
	BundleFile
	Excerpt string
	Partial bool
}

func checkReviewDestination(root *os.Root, name string) error {
	if _, err := root.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return errcode.ExportConflict.New("choose a new ZIP destination for review")
		}
		return errcode.Redact(err, "cannot check the ZIP destination")
	}
	return nil
}

// Skip the generated CSS and optional embedded logo to reach the HTML
// table. Bound both decompression and display, even with a large title.
func reviewExcerpt(ctx context.Context, entry *zip.File, format string) (string, bool, error) {
	const excerpt = 1024
	limit := excerpt
	if format == "html" {
		limit += 1 << 20
	}
	src, err := entry.Open()
	if err != nil {
		return "", false, err
	}
	data, err := io.ReadAll(io.LimitReader(bundleReader{ctx, src}, int64(limit)))
	if err = errors.Join(err, src.Close()); err != nil {
		return "", false, err
	}
	if format == "html" {
		if start := bytes.Index(data, []byte("<thead>")); start >= 0 {
			data = data[start:]
		}
	}
	data = data[:min(len(data), excerpt)]
	return string(data), uint64(len(data)) != entry.UncompressedSize64, nil
}

// Review the already verified ZIP through its pinned descriptor. Keep the
// writer's digest in memory across the prompt. Never trust a reopened path
// or overwrite a destination that appeared during review.
func reviewArchive(ctx context.Context, reader deliveryReader, file *os.File, out *privateFile, receipt DeliveryReceipt, columns int, confirm func(DeliveryReview) error) error {
	if len(receipt.Metadata.MaskedColumns) == 0 {
		return errcode.ExportUnverified.New("review requires at least one masked column, check profile masks or add --mask")
	}
	changed := errcode.ExportUnverified.Wrap(errDeliveryChanged)
	archive, err := zip.NewReader(file, receipt.SizeBytes)
	if err != nil || len(archive.File) != len(receipt.Files)+2 {
		return changed
	}
	review := DeliveryReview{RowCount: receipt.RowCount, ColumnCount: columns, MaskedColumns: slices.Clone(receipt.Metadata.MaskedColumns),
		SizeBytes: receipt.SizeBytes, SHA256: receipt.SHA256}
	for i, f := range receipt.Files {
		entry := archive.File[i]
		if f.Format != "csv" && f.Format != "html" || entry.Name != f.Name || entry.UncompressedSize64 != uint64(f.SizeBytes) {
			return changed
		}
		text, partial, err := reviewExcerpt(ctx, entry, f.Format)
		if err != nil {
			return changed
		}
		review.Files = append(review.Files, ReviewedFile{f, text, partial})
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !reader.unchanged() {
		return changed
	}
	if err := confirm(review); err != nil {
		return errcode.Redact(err, "delivery review was not confirmed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !reader.unchanged() {
		return changed
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil ||
		checkDigest(ctx, file, receipt.SizeBytes, ManifestFile{Size: receipt.SizeBytes, SHA256: receipt.SHA256}) != "match" || !reader.unchanged() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return changed
	}
	name := filepath.Base(receipt.ZIP)
	if err := out.root.Link(out.path, name); err != nil {
		if errors.Is(err, os.ErrExist) {
			return errcode.ExportConflict.New("the ZIP destination appeared during review")
		}
		return errcode.Redact(err, "cannot publish the reviewed ZIP, choose a local directory supporting hard links")
	}
	// Transfer rollback to the final name only after removing the temporary
	// link. Both removals are guarded by the original file identity.
	published := &privateFile{root: out.root, path: name, original: out.original}
	info, err := out.root.Lstat(name)
	if err != nil || !sameDeliveryFile(reader.files[out.path], info) || !reader.unchanged() || out.discard() != nil {
		if published.discard() != nil {
			return errcode.ExportUnverified.New("publication failed, check the destination for a partial or replaced ZIP")
		}
		return changed
	}
	delete(reader.files, out.path)
	reader.files[name] = info
	out.path = name
	return ctx.Err()
}
