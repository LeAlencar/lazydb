package export

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

type cancelAfterWrite struct {
	buf    bytes.Buffer
	cancel context.CancelFunc
}

func (w *cancelAfterWrite) Write(p []byte) (int, error) {
	n, err := w.buf.Write(p)
	w.cancel()
	return n, err
}

type stalledRead struct {
	batch   *db.QueryResult
	release chan struct{}
}

func (r stalledRead) Stream(ctx context.Context, consume func(*db.QueryResult) error) error {
	if err := consume(r.batch); err != nil {
		return err
	}
	<-r.release // Simulate a driver still computing the next row.
	return ctx.Err()
}

func TestGridCancellationDiscardsFileBeforeCursorReturns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "partial.csv")
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		data := &db.QueryResult{Columns: []string{"id"}, Rows: [][]string{{"1"}}}
		read := stalledRead{batch: data, release: make(chan struct{})}
		job := Grid{Source: data, Fields: []Field{{Index: 0}}, Full: read}
		done := make(chan error, 1)
		go func() {
			_, err := job.Write(ctx, path, "csv")
			done <- err
		}()
		synctest.Wait()
		if info, err := os.Stat(path); err != nil || info.Size() == 0 {
			t.Error("expected a flushed batch", err)
		}
		cancel()
		synctest.Wait()
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Error("cancelled export still visible", err)
		}
		if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
			t.Error(err)
		}
		close(read.release)
		if err := <-done; !errors.Is(err, context.Canceled) || readReport(t, path) != "replacement" {
			t.Fatal("late cursor completion changed cancellation or replaced file", err)
		}
	})
}

func TestGridFullReadAcrossBatches(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "rows.db")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	b, err := db.Open(t.Context(), config.Connection{Driver: "sqlite", Database: file}.DSN(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, stmt := range []string{
		"CREATE TABLE vals (id INTEGER PRIMARY KEY, hidden TEXT, label TEXT)",
		"WITH RECURSIVE n(i) AS (VALUES (1) UNION ALL SELECT i+1 FROM n WHERE i<1025) INSERT INTO vals SELECT i,'private',CASE WHEN i>1 THEN 'raw' END FROM n",
	} {
		if _, err := b.ExecuteQuery(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	cols, err := b.DescribeTable(t.Context(), "main", "vals")
	if err != nil {
		t.Fatal(err)
	}
	q := db.TableQuery{Sort: "id", Desc: true}
	page, err := q.BrowsePage(t.Context(), b, "main", "vals", cols, 200, 0, db.PageCursor{})
	if err != nil {
		t.Fatal(err)
	}
	read, err := q.FullRead(b, "main", "vals", cols)
	if err != nil {
		t.Fatal(err)
	}
	job := Grid{Source: page, Fields: []Field{{Index: 2, Mask: true}, {Index: 0}}, Full: read}
	for _, format := range []string{"json", "csv", "html", "markdown"} {
		path := filepath.Join(dir, format)
		if n, err := job.Write(t.Context(), path, format); err != nil || n != 1025 {
			t.Fatalf("%s: %d %v", format, n, err)
		}
		out := readReport(t, path)
		if strings.Contains(out, "private") || strings.Contains(out, "raw") || strings.Contains(out, "hidden") || strings.Contains(out, "Truncated") || strings.Count(out, "REDACTED") != 1024 {
			t.Fatalf("%s partial, unmasked or hidden content", format)
		}
		switch format {
		case "json":
			var v struct {
				Columns   []string
				Rows      [][]any
				Count     int `json:"row_count"`
				Truncated bool
			}
			if json.Unmarshal([]byte(out), &v) != nil || v.Count != 1025 || len(v.Rows) != v.Count || v.Truncated || !slices.Equal(v.Columns, []string{"label", "id"}) || !slices.Equal(v.Rows[0], []any{redacted, "1025"}) || !slices.Equal(v.Rows[1024], []any{nil, "1"}) {
				t.Fatal("invalid streamed JSON")
			}
		case "csv":
			if strings.Count(out, "\n") != 1026 || !strings.HasPrefix(out, "\"label\",\"id\"\n") || !strings.HasSuffix(out, "\\N,\"1\"\n") {
				t.Fatal("invalid streamed CSV")
			}
		case "html":
			if strings.Count(out, "<thead>") != 1 || strings.Count(out, "<tr>") != 1026 || !strings.Contains(out, "1025 rows") {
				t.Fatal("invalid streamed HTML")
			}
		case "markdown":
			if strings.Count(out, "\n") != 1027 || !strings.HasSuffix(out, "| *NULL* | 1 |\n") {
				t.Fatal("invalid streamed Markdown")
			}
		}
		if _, err := job.Write(t.Context(), path, format); !errors.Is(err, fs.ErrExist) || readReport(t, path) != out {
			t.Fatal("overwrote existing file", err)
		}
	}
	if !page.Truncated || page.Rows[0][2] != "raw" {
		t.Fatal("page was modified")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := &cancelAfterWrite{cancel: cancel}
	if _, err := job.writeTo(ctx, w, "csv"); !errors.Is(err, context.Canceled) || w.buf.Len() == 0 || strings.Count(w.buf.String(), "\n") >= 1026 {
		t.Fatal("stream continued after cancellation", err)
	}
	if _, err := b.ExecuteQuery(t.Context(), "ALTER TABLE vals ADD COLUMN extra TEXT"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "stale")
	if _, err := job.Write(t.Context(), path, "json"); err == nil || !strings.Contains(err.Error(), "columns changed") {
		t.Fatal("accepted stale fields", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("incomplete file left after schema change")
	}
}

func TestGridMaskAndSelection(t *testing.T) {
	r := &db.QueryResult{Columns: []string{"a", "a", "a"}, Rows: [][]string{{"unselected\xff", "kept", "masked\xff"}, {"omit", "", "backing"}}, Nulls: [][]bool{nil, {false, false, true}}}
	dir := t.TempDir()
	job := Grid{Source: r, Fields: []Field{{Index: 2, Mask: true}, {Index: 1}}}
	for _, format := range []string{"json", "csv", "html", "markdown"} {
		path := filepath.Join(dir, format)
		if n, err := job.Write(t.Context(), path, format); err != nil || n != 2 {
			t.Fatal(n, err)
		}
		out := readReport(t, path)
		if !strings.Contains(out, "kept") || strings.Count(out, "REDACTED") != 1 || strings.Contains(out, "backing") || strings.Contains(out, "omit") || strings.Contains(out, "unselected") || strings.Contains(out, "masked") {
			t.Fatal("invalid projection", format)
		}
	}
	if r.Rows[0][2] != "masked\xff" || !r.IsNull(1, 2) {
		t.Fatal("modified source")
	}
	for _, fields := range [][]Field{nil, {{Index: -1}}, {{Index: 3}}, {{Index: 1}, {Index: 1}}} {
		job.Fields = fields
		if _, err := job.Write(t.Context(), filepath.Join(dir, "invalid"), "csv"); err == nil {
			t.Fatal("invalid field list", fields)
		}
	}
}

func TestGridEmptyAndCancelled(t *testing.T) {
	b := demoBackend(t)
	cols, err := b.DescribeTable(t.Context(), "main", "orders")
	if err != nil {
		t.Fatal(err)
	}
	q := db.TableQuery{Filters: []db.Filter{{Column: "id", Value: "-1"}}}
	read, err := q.FullRead(b, "main", "orders", cols)
	if err != nil {
		t.Fatal(err)
	}
	data, err := q.Page(t.Context(), b, "main", "orders", cols, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	job := Grid{Source: data, Fields: []Field{{Index: 0}}, Full: read}
	dir := t.TempDir()
	path := filepath.Join(dir, "empty")
	if n, err := job.Write(t.Context(), path, "json"); err != nil || n != 0 || readReport(t, path) != "{\"columns\":[\"id\"],\"rows\":[],\"row_count\":0,\"truncated\":false}\n" {
		t.Fatal(n, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	path = filepath.Join(dir, "cancelled")
	if _, err := job.Write(ctx, path, "csv"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("cancelled export left a file")
	}
}
