package export

import (
	"bufio"
	"context"
	"errors"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
)

// Options selects one or both new report files. A zero Limit reads all rows.
type Options struct {
	Mask             Mask
	CSV, HTML, Title string
	Limit            int
	Progress         func(int) // cumulative row count after each batch
}

// Summary describes the rows and files successfully written by Report.
type Summary struct {
	RowCount  int      `json:"row_count"`
	Truncated bool     `json:"truncated"`
	Files     []string `json:"files"`
}

// Report streams one read-only query into all requested files. Reserve both
// paths before querying and discard the entire set if any output fails.
func Report(ctx context.Context, b db.Backend, sql string, opts Options) (Summary, error) {
	return writeReport(ctx, opts, func(consume func(*db.QueryResult) error) (bool, error) {
		return db.StreamRead(ctx, b, sql, opts.Limit, consume)
	})
}

// Snapshot uses the same file handling as a live report. The caller has
// already applied any row limit. Retain truncation from the original producer.
func Snapshot(ctx context.Context, data *db.QueryResult, opts Options) (Summary, error) {
	return writeReport(ctx, opts, func(consume func(*db.QueryResult) error) (bool, error) {
		if err := consume(data); err != nil {
			return false, err
		}
		return data.Truncated, nil
	})
}

func writeReport(ctx context.Context, opts Options, stream func(func(*db.QueryResult) error) (bool, error)) (summary Summary, err error) {
	if opts.CSV == "" && opts.HTML == "" {
		return Summary{}, errors.New("expected a CSV or HTML report path")
	}
	if opts.Limit < 0 {
		return Summary{}, errors.New("report limit must be non-negative")
	}
	if opts.HTML != "" && !utf8.ValidString(opts.Title) {
		return Summary{}, errors.New("invalid UTF-8 in report title")
	}
	if err := ctx.Err(); err != nil {
		return Summary{}, err
	}

	var files []*privateFile
	defer func() {
		for _, f := range files {
			err = errors.Join(err, f.Close())
		}
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			for _, f := range files {
				err = errors.Join(err, f.discard())
			}
			summary = Summary{}
		}
	}()

	open := func(path string) (*bufio.Writer, error) {
		if path == "" {
			return nil, nil
		}
		f, err := createPrivate(path)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
		summary.Files = append(summary.Files, path)
		return bufio.NewWriter(f), nil
	}
	csv, err := open(opts.CSV)
	if err != nil {
		return Summary{}, err
	}
	html, err := open(opts.HTML)
	if err != nil {
		return Summary{}, err
	}

	columns := 0
	summary.Truncated, err = stream(func(batch *db.QueryResult) error {
		if err := validateBatch(batch, html != nil, summary.RowCount); err != nil {
			return err
		}
		batch, err := opts.Mask.Apply(batch)
		if err != nil {
			return err
		}
		first := columns == 0
		columns = len(batch.Columns)
		if csv != nil {
			writeCSV(csv, batch, first)
			if err := csv.Flush(); err != nil {
				return err
			}
		}
		if html != nil {
			if first {
				writeHTMLHeader(html, opts.Title, batch.Columns)
			}
			writeHTMLRows(html, batch)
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
	if html != nil {
		writeHTMLFooter(html, summary.RowCount, columns, summary.Truncated)
		err = html.Flush()
	}
	return summary, err
}
