package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/lealencar/lazydb/internal/export"
	"golang.org/x/sys/unix"
)

func measureDelivery(ctx context.Context, dir string, rows int) error {
	r, elapsed, err := deliver(ctx, dir, rows)
	if err != nil {
		return fmt.Errorf("deliver: %w", err)
	}
	var delivery, overall unix.Rusage
	if err := unix.Getrusage(unix.RUSAGE_SELF, &delivery); err != nil {
		return err
	}
	start := time.Now()
	if err := checkDelivery(ctx, dir, rows, r); err != nil {
		return fmt.Errorf("check delivery: %w", err)
	}
	scan := time.Since(start)
	if err := unix.Getrusage(unix.RUSAGE_SELF, &overall); err != nil {
		return err
	}
	fmt.Printf("phase=deliver rows=%d elapsed=%s rows/s=%.0f peak_rss_KiB=%d\n",
		rows, elapsed, float64(rows)/elapsed.Seconds(), delivery.Maxrss)
	fmt.Printf("checked_zip_rows=%d zip_bytes=%d csv_bytes=%d html_bytes=%d scan=%s peak_rss_with_scan_KiB=%d\n",
		rows, r.SizeBytes, r.Files[0].SizeBytes, r.Files[1].SizeBytes, scan, overall.Maxrss)
	return nil
}

func deliver(ctx context.Context, dir string, rows int) (export.DeliveryReceipt, time.Duration, error) {
	var receipt export.DeliveryReceipt
	conn, report, err := openReport(ctx, rows)
	if err != nil {
		return receipt, 0, err
	}
	defer conn.Close()
	opts := export.DeliveryOptions{
		ZIP: filepath.Join(dir, "delivery.zip"), Formats: []string{"csv", "html"},
		RequiredMasks: []int{2}, Report: report,
	}
	start := time.Now()
	err = export.Deliver(ctx, conn, query, opts, func(r export.DeliveryReceipt) error {
		receipt = r
		return nil
	})
	return receipt, time.Since(start), err
}

func checkDelivery(ctx context.Context, dir string, rows int, r export.DeliveryReceipt) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m := r.Metadata
	if !r.Verified || r.Version != 1 || r.RowCount != rows || r.Truncated || m.OutputTruncated || m.InputTruncated != nil ||
		m.Scope != "query_result" || m.Limit != rows || m.Completeness != "complete" ||
		!slices.Equal(m.MaskedColumns, []int{2}) || len(r.Files) != 2 ||
		r.Files[0].Format != "csv" || r.Files[1].Format != "html" || r.Summary.Format != "txt" {
		return errors.New("unexpected ZIP receipt")
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || files[0].Name() != "delivery.zip" || r.ZIP != filepath.Join(dir, "delivery.zip") {
		return errors.New("expected only the completed ZIP in the delivery directory")
	}
	f, err := os.Open(r.ZIP)
	if err != nil {
		return err
	}
	defer f.Close()
	digest := sha256.New()
	size, err := io.Copy(digest, f)
	if err != nil || size != r.SizeBytes || fmt.Sprintf("%x", digest.Sum(nil)) != r.SHA256 {
		return errors.New("ZIP size or digest mismatch")
	}
	// NewReader uses ReadAt on the same file. Stream both compressed documents
	// in lockstep without extracting them or keeping their rows in memory.
	z, err := zip.NewReader(f, size)
	if err != nil {
		return err
	}
	if len(z.File) != 4 {
		return errors.New("unexpected ZIP entry count")
	}
	entries := make(map[string]*zip.File)
	for _, entry := range z.File {
		entries[entry.Name] = entry
	}
	var docs [2]io.Reader
	var sums [2]hash.Hash
	for i, file := range r.Files {
		entry := entries["report."+file.Format]
		if entry == nil || entry.Name != file.Name || entry.UncompressedSize64 != uint64(file.SizeBytes) {
			return fmt.Errorf("missing or wrong-sized %s document", file.Format)
		}
		body, err := entry.Open()
		if err != nil {
			return err
		}
		defer body.Close()
		sums[i] = sha256.New()
		docs[i] = io.TeeReader(body, sums[i])
	}
	// compareRows requires EOF on both streams, including the ZIP CRC checks.
	if err := compareRows(ctx, docs[0], docs[1], rows); err != nil {
		return err
	}
	for i, file := range r.Files {
		if fmt.Sprintf("%x", sums[i].Sum(nil)) != file.SHA256 {
			return fmt.Errorf("%s digest mismatch", file.Name)
		}
	}
	summary := []byte(r.SummaryText())
	if !bytes.Contains(summary, fmt.Appendf(nil, "%d rows per file. Complete for the query", rows)) ||
		!bytes.Contains(summary, []byte("Masked columns reported by the export (counting from 1)  3\n")) {
		return errors.New("wrong summary count, completeness or mask")
	}
	if r.Summary.Name != "summary.txt" || r.Summary.SizeBytes != int64(len(summary)) ||
		r.Summary.SHA256 != fmt.Sprintf("%x", sha256.Sum256(summary)) {
		return errors.New("summary size or digest mismatch")
	}
	if err := checkZIPText(entries, "summary.txt", summary); err != nil {
		return err
	}
	inventory, err := json.Marshal(r.BundleInventory)
	if err != nil {
		return err
	}
	return checkZIPText(entries, "inventory.json", append(inventory, '\n'))
}

// Only the two small metadata entries are buffered. Bound each by the
// corresponding expected bytes from the receipt, even for a damaged ZIP.
func checkZIPText(entries map[string]*zip.File, name string, want []byte) error {
	entry := entries[name]
	if entry == nil {
		return fmt.Errorf("missing %s", name)
	}
	body, err := entry.Open()
	if err != nil {
		return err
	}
	defer body.Close()
	got, err := io.ReadAll(io.LimitReader(body, int64(len(want))+1))
	if err != nil || !bytes.Equal(got, want) {
		return fmt.Errorf("%s differs from the receipt", name)
	}
	return nil
}
