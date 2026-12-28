package export

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/lealencar/lazydb/internal/db"
)

// ErrGridColumnsChanged means a full read no longer matches the reviewed headers.
var ErrGridColumnsChanged = errors.New("source columns changed, reload the result and review the fields again")

// Field addresses an original column, even when labels repeat.
type Field struct {
	Index int
	Mask  bool
}

// FullRead delivers all rows in bounded batches, including the headers
// when the result is empty. A partial read must return an error.
type FullRead interface {
	Stream(context.Context, func(*db.QueryResult) error) error
}

// Grid always requires an explicit, nonempty field list. A full read replaces
// the rows but must still match the source headers reviewed by the user.
type Grid struct {
	Source *db.QueryResult
	Fields []Field
	Full   FullRead
}

// Write saves a snapshot with all its original columns.
func Write(path, format string, result *db.QueryResult) error {
	if result == nil {
		return errors.New("no result to export")
	}
	fields := make([]Field, len(result.Columns))
	for i := range fields {
		fields[i].Index = i
	}
	_, err := (Grid{Source: result, Fields: fields}).Write(context.Background(), path, format)
	return err
}

// Write reserves the destination before any read. Never leave an incomplete
// document behind on cancellation, a changed schema or a late cursor error.
func (g Grid) Write(ctx context.Context, path, format string) (int, error) {
	if format != "csv" && format != "json" && format != "markdown" && format != "html" {
		return 0, errors.New("expected export format csv, json, markdown or html")
	}
	if g.Source == nil || len(g.Fields) == 0 {
		return 0, errors.New("no result columns to export")
	}
	seen := make([]bool, len(g.Source.Columns))
	for _, field := range g.Fields {
		if field.Index < 0 || field.Index >= len(seen) || seen[field.Index] {
			return 0, errors.New("invalid export field selection")
		}
		seen[field.Index] = true
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	f, err := createPrivate(nil, path)
	if err != nil {
		return 0, err
	}
	// A driver may stay inside Next after cancellation, even past the
	// terminal's shutdown deadline. Close and discard the partial file
	// independently. Exactly one path owns cleanup, including close errors.
	cleaned := make(chan error, 1)
	stopCleanup := context.AfterFunc(ctx, func() {
		cleaned <- errors.Join(f.Close(), f.discard())
	})
	count, err := g.writeTo(ctx, f, format)
	if !stopCleanup() {
		return 0, errors.Join(ctx.Err(), <-cleaned)
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return 0, errors.Join(err, f.discard())
	}
	return count, nil
}

// Project before encoding or validating text. Omitted and masked bytes must
// never reach a writer, and even a NULL cell can have backing text.
func (g Grid) project(batch *db.QueryResult) (*db.QueryResult, error) {
	if !slices.Equal(g.Source.Columns, batch.Columns) {
		return nil, ErrGridColumnsChanged
	}
	n := len(g.Fields)
	out := &db.QueryResult{
		Columns: make([]string, n), Truncated: batch.Truncated,
		Rows: make([][]string, len(batch.Rows)), Nulls: make([][]bool, len(batch.Rows)),
	}
	for j, f := range g.Fields {
		out.Columns[j] = batch.Columns[f.Index]
	}
	for i, row := range batch.Rows {
		if len(row) != len(batch.Columns) {
			return nil, errors.New("row does not match the result columns")
		}
		cells, nulls := make([]string, n), make([]bool, n)
		for j, f := range g.Fields {
			switch {
			case batch.IsNull(i, f.Index):
				nulls[j] = true
			case f.Mask:
				cells[j] = redacted
			default:
				cells[j] = row[f.Index]
			}
		}
		out.Rows[i], out.Nulls[i] = cells, nulls
	}
	return out, nil
}

func (g Grid) writeTo(ctx context.Context, out io.Writer, format string) (int, error) {
	w := bufio.NewWriter(out)
	count := 0
	first := true
	consume := func(batch *db.QueryResult) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		r, err := g.project(batch)
		if err != nil {
			return err
		}
		if err := validateBatch(r, format != "csv", count); err != nil {
			return err
		}
		switch format {
		case "csv":
			writeCSV(w, r, first)
		case "markdown":
			writeMarkdown(w, r, first)
		case "html":
			if first {
				writeHTMLHeader(w, "", nil)
				writeTableHeader(w, r.Columns, nil)
			}
			writeHTMLRows(w, r, nil)
		case "json":
			if g.Full == nil {
				if err := WriteJSON(w, r); err != nil {
					return err
				}
			} else if err := writeJSONBatch(w, r, count); err != nil {
				return err
			}
		}
		first = false
		count += len(r.Rows)
		return w.Flush()
	}
	if g.Full == nil {
		if err := consume(g.Source); err != nil {
			return 0, err
		}
	} else if err := g.Full.Stream(ctx, consume); err != nil {
		return 0, err
	}
	partial := g.Full == nil && g.Source.Truncated
	switch format {
	case "html":
		writeHTMLFooter(w, count, len(g.Fields), partial, nil)
	case "markdown":
		if partial {
			w.WriteString("\n**Truncated.** More rows were available.\n")
		}
	case "json":
		if g.Full != nil {
			fmt.Fprintf(w, "],\"row_count\":%d,\"truncated\":false}\n", count)
		}
	}
	return count, w.Flush()
}

// For a streamed document the count comes after the positional row array.
func writeJSONBatch(w *bufio.Writer, r *db.QueryResult, offset int) error {
	if offset == 0 {
		columns, err := json.Marshal(r.Columns)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "{\"columns\":%s,\"rows\":[", columns)
	}
	for i := range r.Rows {
		if offset+i > 0 {
			w.WriteByte(',')
		}
		row, err := json.Marshal(jsonRow(r, i))
		if err != nil {
			return err
		}
		if _, err := w.Write(row); err != nil {
			return err
		}
	}
	return nil
}
