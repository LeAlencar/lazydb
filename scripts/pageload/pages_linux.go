package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/rowdata"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

const (
	header      = "id,payload\n"
	recordBytes = 1024
	baseID      = 10_000_000 // Eight decimal digits across both fixtures.
)

type measurements struct {
	bytes                     int64
	setup, first, probe, last time.Duration
}

func measure(ctx context.Context, root, source string, rows int) (m measurements, err error) {
	if source == "csv" {
		if rows < 4*rowdata.PageRows || rows > csvRows {
			return m, errors.New("invalid CSV row count")
		}
	} else if source != "sqlite" || rows < 4*tableview.PageSize || rows > tableRows {
		return m, errors.New("invalid table workload")
	}
	start := time.Now()
	dir, err := os.MkdirTemp(root, "fixture-")
	if err != nil {
		return m, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	path := filepath.Join(dir, "rows."+source)
	if source == "csv" {
		err = writeCSV(ctx, path, rows)
	} else {
		err = writeTable(ctx, path, rows)
	}
	if err != nil {
		return m, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return m, err
	}
	m.bytes, m.setup = info.Size(), time.Since(start)
	if source == "csv" {
		if m.bytes != csvSize(rows) {
			return m, fmt.Errorf("got %d CSV bytes, want %d", m.bytes, csvSize(rows))
		}
		err = m.browseCSV(ctx, path, rows)
	} else {
		err = m.browseTable(ctx, path, rows)
	}
	return m, err
}

func csvSize(rows int) int64 { return int64(len(header)) + int64(rows)*recordBytes }

func writeCSV(ctx context.Context, path string, rows int) (err error) {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	w := bufio.NewWriterSize(f, 1<<20)
	if _, err := w.WriteString(header); err != nil {
		return err
	}
	line := bytes.Repeat([]byte{'x'}, recordBytes)
	line[8], line[recordBytes-1] = ',', '\n'
	for i := 1; i <= rows; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Recheck during generation in case another user fills the volume.
		if rows == csvRows && i%(128<<10) == 0 {
			if err := preflight(filepath.Dir(path), csvSize(rows-i+1)); err != nil {
				return err
			}
		}
		if len(strconv.AppendInt(line[:0], int64(baseID+i), 10)) != 8 {
			return errors.New("expected an eight-digit CSV ID")
		}
		if _, err := w.Write(line); err != nil {
			return err
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	return f.Sync()
}

func writeTable(ctx context.Context, path string, rows int) (err error) {
	uri := url.URL{Scheme: "file", Path: path}
	pool, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, pool.Close()) }()
	if _, err := pool.ExecContext(ctx, "CREATE TABLE items(id INTEGER PRIMARY KEY, payload TEXT NOT NULL)"); err != nil {
		return err
	}
	_, err = pool.ExecContext(ctx, `
		WITH RECURSIVE seq(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM seq WHERE i < ?)
		INSERT INTO items SELECT ?+i, 'ok' FROM seq`, rows, baseID)
	return err
}

func checkPage(data *db.QueryResult, start, size, rows int, more bool) error {
	if len(data.Rows) != min(size, rows-start) || data.Truncated != more {
		return fmt.Errorf("unexpected page at row %d: length=%d truncated=%t", start, len(data.Rows), data.Truncated)
	}
	for i, row := range data.Rows {
		id := baseID + start + i + 1
		if len(row) != 2 || row[0] != strconv.Itoa(id) {
			return fmt.Errorf("expected ID %d at row %d", id, start+i)
		}
	}
	return nil
}

// walk checks both ends of the fixture, including a canceled jump and a
// successful retry using the very same reader. No operation retains a page history.
func (m *measurements) walk(ctx context.Context, opened time.Time, last int, cancelDelay time.Duration, read func(context.Context, int) error) error {
	if err := read(ctx, 0); err != nil {
		return err
	}
	m.first = time.Since(opened)
	for _, page := range []int{1, 2, 1, 0} {
		if err := read(ctx, page); err != nil {
			return err
		}
	}

	probe, cancel := context.WithCancel(ctx)
	start := time.Now()
	if cancelDelay > 0 {
		defer time.AfterFunc(cancelDelay, cancel).Stop()
	} else {
		cancel()
	}
	err := read(probe, last)
	m.probe = time.Since(start)
	cancel()
	if !errors.Is(err, context.Canceled) {
		return fmt.Errorf("expected canceled jump, got %v", err)
	}

	start = time.Now()
	if err := read(ctx, last); err != nil {
		return err
	}
	m.last = time.Since(start)
	for _, page := range []int{last - 1, last, last - 1, last, 0} {
		if err := read(ctx, page); err != nil {
			return err
		}
	}
	return nil
}

func (m *measurements) browseCSV(ctx context.Context, path string, rows int) error {
	start := time.Now()
	p, err := rowdata.OpenPager(ctx, path, "csv", 0)
	if err != nil {
		return err
	}
	defer p.Close()
	const size = rowdata.PageRows
	last := (rows - 1) / size
	total := -1
	// Only the full scan reliably outlasts a timer.
	var delay time.Duration
	if rows == csvRows {
		delay = 10 * time.Millisecond
	}
	return m.walk(ctx, start, last, delay, func(ctx context.Context, page int) error {
		target := page * size
		if page == last && total < 0 {
			target = math.MaxInt
		}
		window, err := p.Read(ctx, target)
		if err != nil {
			return err
		}
		if page == last {
			total = rows
		}
		if window.Start != page*size || window.Total != total {
			return fmt.Errorf("CSV page %d: start=%d total=%d", page, window.Start, window.Total)
		}
		return checkPage(window.Data, window.Start, size, rows, false)
	})
}

func (m *measurements) browseTable(ctx context.Context, path string, rows int) error {
	start := time.Now()
	conn, err := db.Open(ctx, "sqlite:"+url.PathEscape(path), true)
	if err != nil {
		return err
	}
	defer conn.Close()
	cols, err := conn.DescribeTable(ctx, "main", "items")
	if err != nil {
		return err
	}
	const size = tableview.PageSize
	last := (rows - 1) / size
	var q db.TableQuery
	var data *db.QueryResult
	prev := -1
	var delay time.Duration
	if rows == tableRows {
		delay = time.Millisecond
	}
	err = m.walk(ctx, start, last, delay, func(ctx context.Context, page int) error {
		var cursor db.PageCursor
		if page != 0 && (page == prev-1 || page == prev+1) {
			cursor = q.Cursor(cols, data, page < prev)
		}
		result, err := q.BrowsePage(ctx, conn, "main", "items", cols, size, page, cursor)
		if err != nil {
			return err
		}
		data, prev = result, page
		return checkPage(data, page*size, size, rows, page < last)
	})
	if err != nil {
		return err
	}
	count, err := conn.CountRows(ctx, "main", "items")
	if err != nil {
		return err
	}
	if count != rows {
		return fmt.Errorf("got %d SQLite rows, want %d", count, rows)
	}
	return nil
}
