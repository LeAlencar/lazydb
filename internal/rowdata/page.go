package rowdata

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/lealencar/lazydb/internal/db"
)

const (
	PageRows       = 128
	MaxRecordBytes = 1 << 20
	pageBytes      = 2 << 20
)

// Page contains a window of rows, with zero-based source coordinates. Total
// stays negative until we have observed EOF, a local limit or a Parquet footer.
type Page struct {
	Data         *db.QueryResult
	Start, Total int
}

type pageSource interface {
	seek(context.Context, int) (int, error)
	next(int) ([]string, []bool, error)
	close()
}

// Pager has one owner. Check may also run on the UI thread while a scan runs.
type Pager struct {
	file         *os.File
	info         os.FileInfo
	src          pageSource
	columns      []string
	limit, total int
	truncated    bool
}

func OpenPager(ctx context.Context, path, format string, limit int) (*Pager, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if path == "" || path == "-" || strings.Contains(path, "://") || strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//") {
		return nil, errors.New("supply a local regular file with --file")
	}
	// Check before opening so a named pipe cannot block waiting for a writer.
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("expected a readable local regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open local input file")
	}
	p := &Pager{file: f, info: info, limit: limit, total: -1}
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		f.Close()
		return nil, errChanged
	}
	if format == "parquet" {
		err = p.openParquet(ctx)
	} else {
		err = p.openText(ctx, format)
	}
	if err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

func (p *Pager) Close() {
	if p.src != nil {
		p.src.close()
	}
	p.file.Close()
}

var errChanged = errors.New("input file changed or disappeared, reopen it to browse again")

func (p *Pager) Check() error {
	info, err := os.Stat(p.file.Name())
	if err != nil || !os.SameFile(p.info, info) || p.info.Size() != info.Size() || !p.info.ModTime().Equal(info.ModTime()) {
		return errChanged
	}
	return nil
}

// Read returns the page containing target, clamped at EOF. A large forward
// jump builds sparse offsets without keeping the skipped rows. Byte-heavy
// pages end early but always break at multiples of PageRows, so backwards
// navigation can reconstruct the same boundaries.
func (p *Pager) Read(ctx context.Context, target int) (Page, error) {
	if err := ctx.Err(); err != nil {
		return Page{}, err
	}
	if err := p.Check(); err != nil {
		return Page{}, err
	}
	if p.total >= 0 {
		target = min(target, p.total-1)
	}
	target = max(0, target)
	start, err := p.src.seek(ctx, target/PageRows*PageRows)
	if err != nil {
		return Page{}, err
	}
	var data db.QueryResult
	size := 0
	for row := start; ; row++ {
		if err := ctx.Err(); err != nil {
			return Page{}, err
		}
		if p.total >= 0 && row >= p.total {
			break
		}
		values, nulls, err := p.src.next(row)
		if ctx.Err() != nil {
			return Page{}, ctx.Err()
		}
		if err == io.EOF {
			p.total = row
			break
		}
		if err != nil {
			return Page{}, fmt.Errorf("data row %d: %w", row+1, err)
		}
		if p.limit > 0 && row == p.limit {
			p.total, p.truncated = row, true
			break
		}
		if len(values) != len(p.columns) {
			return Page{}, fmt.Errorf("data row %d: width does not match columns", row+1)
		}
		if size >= pageBytes || row%PageRows == 0 {
			start, size, data = row, 0, db.QueryResult{}
		}
		for _, v := range values {
			size += len(v)
		}
		data.Rows = append(data.Rows, values)
		data.Nulls = append(data.Nulls, nulls)
		if row >= target && (size >= pageBytes || (row+1)%PageRows == 0) && row+1 != p.limit {
			break
		}
	}
	if err := p.Check(); err != nil {
		return Page{}, err
	}
	if len(p.columns) == 0 {
		return Page{}, errors.New("no columns found, supply a header or a columns and rows object")
	}
	if len(data.Rows) == 0 && p.total > 0 {
		// EOF exactly at a page boundary. The discovered total makes the
		// retry land in the preceding page.
		return p.Read(ctx, p.total-1)
	}
	data.Columns, data.Truncated = p.columns, p.truncated
	return Page{Data: &data, Start: start, Total: p.total}, nil
}
