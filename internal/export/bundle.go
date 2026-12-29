package export

import (
	"archive/zip"
	"context"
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

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
)

type BundleOptions struct {
	Receipt, ZIP   string
	Include        []string
	ReviewedStatus string
}

// BundleInventory is both inventory.json and the command's JSON result.
// Only generated entry names cross this boundary, never local paths.
type BundleInventory struct {
	Version   int          `json:"version"`
	RowCount  int          `json:"row_count"`
	Truncated bool         `json:"truncated"`
	Metadata  Metadata     `json:"metadata"`
	Files     []BundleFile `json:"files"`
	Summary   BundleFile   `json:"summary"`
}

type BundleFile struct {
	Name      string `json:"name"`
	Format    string `json:"format"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
}

type bundleInput struct {
	file   *os.File
	info   os.FileInfo
	format string
}

// Bundle copies only the caller's selection from one reviewed export. Pin
// the regular input files before reserving a new private destination.
func Bundle(ctx context.Context, opts BundleOptions) (BundleInventory, error) {
	if err := ctx.Err(); err != nil {
		return BundleInventory{}, err
	}
	receipt, receiptInfo, err := openBundleInput(opts.Receipt)
	if err != nil {
		return BundleInventory{}, fmt.Errorf("receipt: %w", err)
	}
	s, err := readBundleReceipt(receipt)
	receipt.Close()
	if err != nil {
		return BundleInventory{}, err
	}
	status := s.Metadata.Completeness
	if status == "complete" && opts.ReviewedStatus != "" {
		return BundleInventory{}, errcode.InvalidInput.New("omit --reviewed-status for a complete result")
	}
	if status != "complete" && opts.ReviewedStatus != status {
		return BundleInventory{}, errcode.InvalidInput.New("review the " + status + " result before sharing, then pass --reviewed-status " + status)
	}
	if len(opts.Include) == 0 || len(opts.Include) > len(s.Files) {
		return BundleInventory{}, errcode.InvalidInput.New("select one or more distinct files from the receipt")
	}
	var inputs []bundleInput
	for i, path := range opts.Include {
		if !slices.Contains(s.Files, path) {
			return BundleInventory{}, errcode.InvalidInput.New("each --include must exactly match a file in the receipt")
		}
		format := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
		switch format {
		case "csv", "pdf", "html", "xlsx", "parquet":
		default:
			return BundleInventory{}, errcode.InvalidInput.New("expected a .csv, .pdf, .html, .xlsx or .parquet export")
		}
		file, info, err := openBundleInput(path)
		if err != nil {
			return BundleInventory{}, fmt.Errorf("input %d: %w", i+1, err)
		}
		defer file.Close()
		if os.SameFile(info, receiptInfo) || info.Size() == 0 {
			return BundleInventory{}, errcode.InvalidInput.New("select nonempty report files separate from the receipt")
		}
		for _, prev := range inputs {
			if prev.format == format || os.SameFile(info, prev.info) {
				return BundleInventory{}, errcode.InvalidInput.New("select each report file and format only once")
			}
		}
		inputs = append(inputs, bundleInput{file, info, format})
	}
	root, err := bundleDir(opts.ZIP)
	if err != nil {
		return BundleInventory{}, fmt.Errorf("destination: %w", err)
	}
	defer root.Close()
	out, err := createPrivate(root, filepath.Base(opts.ZIP))
	if err != nil {
		return BundleInventory{}, errcode.Redact(err, "cannot create the ZIP, choose a new file in a writable directory")
	}
	inventory := BundleInventory{Version: 1, RowCount: s.RowCount, Truncated: s.Truncated, Metadata: *s.Metadata}
	err = inventory.write(ctx, out, inputs, "")
	err = errors.Join(err, out.Close(), ctx.Err())
	if err != nil {
		message := "could not finish the ZIP, check the input files and available space"
		if out.discard() != nil {
			message += " and check the destination for a partial file"
		} else if ctx.Err() != nil {
			return BundleInventory{}, ctx.Err()
		}
		return BundleInventory{}, errcode.Redact(err, message)
	}
	return inventory, nil
}

func (b *BundleInventory) write(ctx context.Context, out io.Writer, inputs []bundleInput, comparison string) error {
	archive := zip.NewWriter(out)
	for _, input := range inputs {
		entry, err := addBundleFile(ctx, archive, "report."+input.format, input.format, io.LimitReader(input.file, input.info.Size()))
		if err != nil {
			return err
		}
		after, err := input.file.Stat()
		if err != nil || entry.SizeBytes != input.info.Size() || after.Size() != entry.SizeBytes || !after.ModTime().Equal(input.info.ModTime()) {
			return errors.New("report changed during bundling")
		}
		b.Files = append(b.Files, entry)
	}
	summary, err := addBundleFile(ctx, archive, "summary.txt", "txt", strings.NewReader(b.SummaryText()+comparison))
	if err != nil {
		return err
	}
	b.Summary = summary
	w, err := bundleEntry(archive, "inventory.json")
	if err != nil {
		return err
	}
	if err := json.NewEncoder(w).Encode(b); err != nil {
		return err
	}
	return archive.Close()
}

func bundleEntry(archive *zip.Writer, name string) (io.Writer, error) {
	header := &zip.FileHeader{Name: name, Method: zip.Deflate}
	header.SetMode(0600)
	return archive.CreateHeader(header)
}

func addBundleFile(ctx context.Context, archive *zip.Writer, name, format string, src io.Reader) (BundleFile, error) {
	w, err := bundleEntry(archive, name)
	if err != nil {
		return BundleFile{}, err
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, hash), bundleReader{ctx, src})
	if err != nil {
		return BundleFile{}, err
	}
	return BundleFile{Name: name, Format: format, SizeBytes: n, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

type bundleReader struct {
	ctx context.Context
	src io.Reader
}

func (r bundleReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}

// SummaryText explains the scope and any known omissions without parsing
// cells. Keep long mask lists in the machine-readable inventory.
func (b BundleInventory) SummaryText() string {
	var text strings.Builder
	fmt.Fprintf(&text, "Report summary\n==============\n\n%s per file. ", db.RowCountLabel(b.RowCount))
	m := b.Metadata
	switch m.Completeness {
	case "incomplete":
		text.WriteString("Incomplete result. Some rows are missing.\n")
		if m.InputTruncated != nil && *m.InputTruncated {
			text.WriteString("The source supplied a partial result.\n")
		}
		if m.OutputTruncated {
			fmt.Fprintf(&text, "The export stopped at its limit of %s.\n", db.RowCountLabel(m.Limit))
		}
	case "unknown":
		text.WriteString("Completeness unknown. The source did not say whether it supplied all rows.\n")
	default:
		if m.Scope == queryResult {
			text.WriteString("Complete for the query, including its filters and limits.\n")
		} else {
			text.WriteString("Complete according to the supplied data's producer.\n")
		}
	}
	text.WriteString("\nMasked columns reported by the export (counting from 1)  ")
	if len(m.MaskedColumns) == 0 {
		text.WriteString("None")
	}
	for i, col := range m.MaskedColumns {
		if i == 12 {
			fmt.Fprintf(&text, " and %d more", len(m.MaskedColumns)-i)
			break
		}
		if i > 0 {
			text.WriteString(", ")
		}
		fmt.Fprint(&text, uint64(col)+1)
	}
	text.WriteString("\nThe bundle copies files unchanged. Masking has not been independently verified.\n\n")
	text.WriteString("Files\n-----\n")
	for _, file := range b.Files {
		hint := map[string]string{
			"csv":     "Import as text to avoid evaluating formulas.",
			"pdf":     "Use for printing.",
			"html":    "Open offline in a browser.",
			"xlsx":    "Open in a spreadsheet.",
			"parquet": "Use for columnar analysis.",
		}[file.Format]
		fmt.Fprintf(&text, "%-15s %d bytes  %s\n", file.Name, file.SizeBytes, hint)
	}
	text.WriteString("\nSee inventory.json for SHA-256 checksums and zero-based mask indexes.\n")
	return text.String()
}
