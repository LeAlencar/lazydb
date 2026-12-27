// Package export writes private snapshots and streaming query reports.
package export

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
)

// Write creates a new private file. Exclusive creation protects existing files
// and symlinks even if another process chooses the same path concurrently.
func Write(path, format string, result *db.QueryResult) error {
	if format != "csv" && format != "json" && format != "markdown" && format != "html" {
		return errors.New("expected export format csv, json, markdown or html")
	}
	if err := validateBatch(result, format != "csv", 0); err != nil {
		return err
	}
	f, err := createPrivate(nil, path)
	if err != nil {
		return err
	}
	err = errors.Join(writeResult(f, format, result), f.Close())
	if err != nil {
		return errors.Join(err, f.discard())
	}
	return nil
}

type privateFile struct {
	*os.File
	original os.FileInfo
	root     *os.Root
	path     string
}

func createPrivate(root *os.Root, path string) (*privateFile, error) {
	open, remove := os.OpenFile, os.Remove
	if root != nil {
		open, remove = root.OpenFile, root.Remove
	}
	f, err := open(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			err = errcode.ExportConflict.Wrap(err)
		}
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		return nil, errors.Join(err, f.Close(), remove(path))
	}
	return &privateFile{f, info, root, path}, nil
}

// A path can be replaced while a long-running query is streaming. Use the
// same directory handle for exclusive creation, identity checks and cleanup.
func (f *privateFile) discard() error {
	lstat, remove := os.Lstat, os.Remove
	if f.root != nil {
		lstat, remove = f.root.Lstat, f.root.Remove
	}
	current, err := lstat(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !os.SameFile(f.original, current) {
		return fmt.Errorf("skipped cleanup of replaced export %q", f.path)
	}
	return remove(f.path)
}

// CSV preserves raw bytes. The other formats require valid UTF-8.
func validateBatch(result *db.QueryResult, text bool, offset int) error {
	if result == nil || len(result.Columns) == 0 {
		return errors.New("no result columns to export")
	}
	for i, row := range result.Rows {
		if len(row) != len(result.Columns) {
			return fmt.Errorf("row %d does not match the result columns", offset+i+1)
		}
		if !text {
			continue
		}
		for j, value := range row {
			if !utf8.ValidString(value) && !result.IsNull(i, j) {
				return fmt.Errorf("invalid UTF-8 in row %d, column %d", offset+i+1, j+1)
			}
		}
	}
	for j, name := range result.Columns {
		if text && !utf8.ValidString(name) {
			return fmt.Errorf("invalid UTF-8 in column name %d", j+1)
		}
	}
	return nil
}

// WriteJSON encodes the positional query contract. Keep duplicate labels,
// column order, SQL NULL and empty strings distinct across CLI and file output.
func WriteJSON(out io.Writer, result *db.QueryResult) error {
	return WritePageJSON(out, result, "")
}

// WritePageJSON adds a continuation only when a paged query has another row.
func WritePageJSON(out io.Writer, result *db.QueryResult, next string) error {
	rows := make([][]*string, len(result.Rows))
	for i, row := range result.Rows {
		rows[i] = make([]*string, len(row))
		for j := range row {
			if !result.IsNull(i, j) {
				rows[i][j] = &row[j]
			}
		}
	}
	data := map[string]any{
		"columns": result.Columns, "rows": rows, "row_count": len(rows), "truncated": result.Truncated,
	}
	if next != "" {
		data["next_page_token"] = next
	}
	return json.NewEncoder(out).Encode(data)
}

func writeResult(out io.Writer, format string, result *db.QueryResult) error {
	if format == "json" {
		return WriteJSON(out, result)
	}

	w := bufio.NewWriter(out)
	switch format {
	case "csv":
		writeCSV(w, result, true)
	case "html":
		writeHTMLHeader(w, "", nil)
		writeTableHeader(w, result.Columns)
		writeHTMLRows(w, result)
		writeHTMLFooter(w, len(result.Rows), len(result.Columns), result.Truncated, nil)
	case "markdown":
		writeMarkdown(w, result)
	}
	return w.Flush()
}

func writeCSV(w *bufio.Writer, result *db.QueryResult, header bool) {
	// Quote every text field so a literal "\N" and an empty string both
	// survive COPY ... FORMAT CSV NULL '\N', even in a one-column result.
	writeRow := func(i int, row []string) {
		for j, value := range row {
			if j > 0 {
				w.WriteByte(',')
			}
			if i >= 0 && result.IsNull(i, j) {
				w.WriteString(`\N`)
			} else {
				w.WriteByte('"')
				w.WriteString(strings.ReplaceAll(value, `"`, `""`))
				w.WriteByte('"')
			}
		}
		w.WriteByte('\n')
	}
	if header {
		writeRow(-1, result.Columns)
	}
	for i, row := range result.Rows {
		writeRow(i, row)
	}
}

var markdownEscapes = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;",
	"\\", "\\\\", "|", "\\|", "`", "\\`", "*", "\\*", "_", "\\_", "~", "\\~",
	"[", "\\[", "]", "\\]", "\r", "&#13;", "\n", "<br>", "\t", "&#9;", "\x1b", "&#27;",
)

func writeMarkdown(w *bufio.Writer, result *db.QueryResult) {
	writeRow := func(i int, row []string) {
		w.WriteByte('|')
		for j, value := range row {
			w.WriteByte(' ')
			if i >= 0 && result.IsNull(i, j) {
				w.WriteString("*NULL*")
			} else {
				markdownEscapes.WriteString(w, value)
			}
			w.WriteString(" |")
		}
		w.WriteByte('\n')
	}
	writeRow(-1, result.Columns)
	w.WriteString("|" + strings.Repeat(" --- |", len(result.Columns)) + "\n")
	for i, row := range result.Rows {
		writeRow(i, row)
	}
	if result.Truncated {
		w.WriteString("\n**Truncated.** More rows were available.\n")
	}
}
