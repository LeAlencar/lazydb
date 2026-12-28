package export

import (
	"bufio"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/chart"
	"github.com/lealencar/lazydb/internal/contract"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
)

// Options selects one or more new report files. A zero Limit reads all rows.
type Options struct {
	Root             *os.Root       // optional directory for all output names
	MaxBytes         int64          // combined encoded output budget, zero for unlimited
	Pending          *PendingReport // optional rollback handle until the caller accepts the receipt
	Manifest         string         // optional local delivery manifest beside the report files
	Sync             bool           // flush completed files to storage before closing
	Chart            *chart.Spec
	Contract         *contract.Contract
	Mask             Mask
	PDF              string
	CSV, HTML, Title string
	Theme            *ReportTheme
	XLSX             string
	Parquet          string
	Limit            int
	RequireComplete  bool           // discard all outputs unless receipt metadata confirms completeness
	Progress         func(int)      // cumulative row count after each batch
	Args             []any          // bound by the driver for live reports
	stage            *deliveryStage // retain the trusted declaration and file identities through packaging

	// Snapshot received an explicit producer flag, including false.
	InputTruncationKnown bool
}

// Summary includes metadata for single-result reports and snapshots.
// Multi-sheet workbooks have their own per-sheet summaries.
type Summary struct {
	RowCount  int       `json:"row_count"`
	Truncated bool      `json:"truncated"`
	Files     []string  `json:"files"`
	Manifest  string    `json:"manifest,omitempty"`
	Metadata  *Metadata `json:"metadata,omitempty"`
}

// PendingReport lets a caller reject a completed export after validating its
// receipt. Keep the original file identities and directory for safe cleanup.
type PendingReport struct {
	Bytes int64
	files []*privateFile
}

func (p *PendingReport) Discard() error {
	var err error
	for _, f := range p.files {
		err = errors.Join(err, f.discard())
	}
	return err
}

// Link publishes a single staged file under a new name in the same root.
// Discard still removes only the staging name. The caller must sync the
// directory before recording a durable checkpoint.
func (p *PendingReport) Link(name string) error {
	if len(p.files) != 1 || p.files[0].root == nil {
		return errors.New("expected a single staged report in a directory")
	}
	f := p.files[0]
	current, err := f.root.Lstat(f.path)
	if err != nil || !os.SameFile(current, f.original) || current.Size() != p.Bytes {
		return errors.New("staged report was replaced")
	}
	if err := f.root.Link(f.path, name); err != nil {
		return err
	}
	if info, err := f.root.Lstat(name); err != nil || !os.SameFile(info, f.original) || info.Size() != p.Bytes {
		return errors.New("published report was replaced")
	}
	return nil
}

// Report streams one read-only query into all requested files. Reserve all
// paths before querying and discard the entire set if any output fails.
func Report(ctx context.Context, b db.Backend, sql string, opts Options) (Summary, error) {
	return writeReport(ctx, opts, Metadata{Scope: queryResult}, func(consume func(*db.QueryResult) error) (bool, error) {
		// Only a chart needs the entire masked series before writing the table.
		if opts.Chart != nil {
			data, err := ReadBounded(ctx, b, sql, opts.Limit, opts.Mask, opts.Args...)
			if err != nil {
				return false, err
			}
			return data.Truncated, consume(data)
		}
		// Driver errors can quote even masked values, including when the
		// first batch is still filling. Preserve consumer errors separately.
		var writeErr error
		truncated, err := db.StreamRead(ctx, b, sql, opts.Limit, func(batch *db.QueryResult) error {
			writeErr = consume(batch)
			return writeErr
		}, opts.Args...)
		if err != nil && writeErr == nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			return false, errcode.Redact(err, "report query failed, check the connection and read-only SQL")
		}
		return truncated, err
	})
}

// Snapshot records the producer's flag before applying the local row limit.
func Snapshot(ctx context.Context, data *db.QueryResult, opts Options) (Summary, error) {
	meta := Metadata{Scope: suppliedRows}
	if data != nil && (data.Truncated || opts.InputTruncationKnown) {
		meta.InputTruncated = new(data.Truncated)
	}
	return writeReport(ctx, opts, meta, func(consume func(*db.QueryResult) error) (bool, error) {
		rows, limited := data.Limited(opts.Limit)
		return limited, consume(rows)
	})
}

func writeReport(ctx context.Context, opts Options, meta Metadata, stream func(func(*db.QueryResult) error) (bool, error)) (summary Summary, err error) {
	if opts.CSV == "" && opts.PDF == "" && opts.HTML == "" && opts.XLSX == "" && opts.Parquet == "" {
		return Summary{}, errors.New("expected a CSV, PDF, HTML, XLSX or Parquet report path")
	}
	if opts.MaxBytes < 0 {
		return Summary{}, errors.New("report byte limit must be non-negative")
	}
	if opts.Chart != nil && opts.HTML == "" {
		return Summary{}, errors.New("chart file output requires HTML")
	}
	if opts.Limit < 0 {
		return Summary{}, errors.New("report limit must be non-negative")
	}
	if (opts.PDF != "" || opts.HTML != "") && !utf8.ValidString(opts.Title) {
		return Summary{}, errors.New("invalid UTF-8 in report title")
	}
	if err := ctx.Err(); err != nil {
		return Summary{}, err
	}

	if opts.Pending != nil && opts.MaxBytes == 0 {
		opts.MaxBytes = math.MaxInt64 // count bytes even without a configured limit
	}
	remaining := opts.MaxBytes
	var files []*privateFile
	var columns []string
	var delivery *manifestWriter
	if opts.Manifest != "" {
		if opts.Root != nil || opts.Pending != nil || opts.MaxBytes != 0 || meta.Scope != queryResult {
			return Summary{}, errors.New("delivery manifests require local query report paths")
		}
		delivery, err = newManifestWriter(opts)
		if err != nil {
			return Summary{}, err
		}
		opts.Root = delivery.file.root
		if opts.stage == nil {
			defer opts.Root.Close()
		}
		summary.Manifest = opts.Manifest
	}
	defer func() {
		for _, f := range files {
			if err == nil && opts.Sync {
				err = f.Sync()
			}
			err = errors.Join(err, f.Close())
		}
		if delivery != nil {
			err = delivery.finish(ctx, summary, len(columns), files, err)
			files = append(files, delivery.file)
		}
		if err == nil {
			err = ctx.Err()
		}
		pending := PendingReport{Bytes: opts.MaxBytes - remaining, files: files}
		if err != nil {
			err = errors.Join(err, pending.Discard())
			summary = Summary{}
		} else if opts.Pending != nil {
			*opts.Pending = pending
		} else if opts.stage != nil {
			opts.stage.pending = pending
			opts.stage.declared = delivery.declared
		}
	}()

	open := func(path, format string) (*bufio.Writer, error) {
		if path == "" {
			return nil, nil
		}
		name := path
		if delivery != nil {
			name = filepath.Base(path)
		}
		f, err := createPrivate(opts.Root, name)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
		summary.Files = append(summary.Files, path)
		if delivery != nil {
			return bufio.NewWriter(delivery.writer(f, format)), nil
		}
		if opts.MaxBytes > 0 {
			return bufio.NewWriter(budgetWriter{f, &remaining}), nil
		}
		return bufio.NewWriter(f), nil
	}
	csv, err := open(opts.CSV, "csv")
	if err != nil {
		return Summary{}, err
	}
	pdf, err := open(opts.PDF, "pdf")
	if err != nil {
		return Summary{}, err
	}
	html, err := open(opts.HTML, "html")
	if err != nil {
		return Summary{}, err
	}
	xlsx, err := open(opts.XLSX, "xlsx")
	if err != nil {
		return Summary{}, err
	}
	parquet, err := open(opts.Parquet, "parquet")
	if err != nil {
		return Summary{}, err
	}

	var doc *pdfReport
	var book *workbook
	var columnar *parquetWriter
	var hide []bool
	meta.Limit, meta.MaxBytes = opts.Limit, opts.MaxBytes
	meta.OutputTruncated, err = stream(func(batch *db.QueryResult) error {
		if err := validateBatch(batch, html != nil || xlsx != nil, summary.RowCount); err != nil {
			return err
		}
		var err error
		first := columns == nil
		if first {
			columns = slices.Clone(batch.Columns)
			hide, err = meta.resolveMask(opts.Mask, columns)
			if err != nil {
				return err
			}
			// ReadBounded already applied this mask before buffering the series.
			if opts.Chart != nil && meta.Scope == queryResult {
				hide = nil
			}
		} else if !slices.Equal(columns, batch.Columns) {
			return errors.New("report columns changed between batches")
		}
		if hide != nil {
			batch, err = applyMask(batch, hide)
			if err != nil {
				return err
			}
		}
		if err := opts.Contract.CheckBatch(ctx, batch, summary.RowCount); err != nil {
			return err
		}
		if xlsx != nil {
			if first {
				book, err = newWorkbook(xlsx, batch.Columns)
				if err != nil {
					return err
				}
			}
			if err := book.writeRows(batch.Rows, batch.IsNull); err != nil {
				return err
			}
		}
		if parquet != nil {
			if first {
				columnar, err = newParquetWriter(parquet, batch.Columns)
				if err != nil {
					return err
				}
			}
			if err := columnar.writeRows(ctx, batch); err != nil {
				return err
			}
		}
		if csv != nil {
			writeCSV(csv, batch, first)
			if err := csv.Flush(); err != nil {
				return err
			}
		}
		if pdf != nil {
			if first {
				doc, err = newPDF(opts.Title, batch.Columns)
				if err != nil {
					return err
				}
			}
			if err := doc.writeBatch(ctx, batch, summary.RowCount); err != nil {
				return err
			}
		}
		if html != nil {
			if first {
				writeHTMLHeader(html, opts.Title, opts.Theme)
				if opts.Chart != nil {
					plot, err := chart.New(*opts.Chart, batch)
					if err != nil {
						return err
					}
					plot.HTML(html)
				}
				writeTableHeader(html, batch.Columns, opts.Theme)
			}
			writeHTMLRows(html, batch, opts.Theme)
			if err := html.Flush(); err != nil {
				return err
			}
		}
		summary.RowCount += len(batch.Rows)
		if opts.Progress != nil {
			opts.Progress(summary.RowCount)
		}
		return ctx.Err()
	})
	if err != nil {
		return Summary{}, err
	}
	if err := opts.Contract.Finish(summary.RowCount); err != nil {
		return Summary{}, err
	}
	summary.finishMetadata(meta)
	if opts.RequireComplete {
		if err := summary.Metadata.requireComplete(); err != nil {
			return Summary{}, err
		}
	}
	if doc != nil {
		if err := doc.finish(ctx, pdf, summary); err != nil {
			return Summary{}, err
		}
	}
	if html != nil {
		writeHTMLFooter(html, summary.RowCount, len(columns), summary.Truncated, opts.Theme)
		if err := html.Flush(); err != nil {
			return Summary{}, err
		}
	}
	if book != nil {
		if err := book.finish(summary.Truncated); err != nil {
			return Summary{}, err
		}
		if err := xlsx.Flush(); err != nil {
			return Summary{}, err
		}
	}
	if columnar != nil {
		if err := columnar.finish(ctx, summary.Truncated); err != nil {
			return Summary{}, err
		}
		err = parquet.Flush()
	}
	return summary, err
}

// The report writes all formats synchronously. Count actual bytes, including
// headers, escaping and the compressed workbook, against one shared limit.
type budgetWriter struct {
	out       io.Writer
	remaining *int64
}

var ErrByteLimit = errors.New("report exceeds byte limit")

func (w budgetWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > *w.remaining {
		return 0, ErrByteLimit
	}
	n, err := w.out.Write(p)
	*w.remaining -= int64(n)
	return n, err
}
