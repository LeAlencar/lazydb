// Package export writes snapshots of the rows already loaded by the browser.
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
)

// Write creates a new private file. Exclusive creation protects existing files
// and symlinks even if another process chooses the same path concurrently.
func Write(path, format string, result *db.QueryResult) error {
	if result == nil || len(result.Columns) == 0 {
		return errors.New("no result columns to export")
	}
	if format != "csv" && format != "json" && format != "markdown" {
		return errors.New("expected export format csv, json or markdown")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	err = errors.Join(writeResult(f, format, result), f.Close())
	if err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

func writeResult(out io.Writer, format string, result *db.QueryResult) error {
	// Avoid silently replacing invalid text in the JSON encoder.
	for i, row := range result.Rows {
		if len(row) != len(result.Columns) {
			return fmt.Errorf("row %d does not match the result columns", i+1)
		}
		if format == "csv" {
			continue
		}
		for j, value := range row {
			if !utf8.ValidString(value) && !result.IsNull(i, j) {
				return fmt.Errorf("invalid UTF-8 in row %d, column %d", i+1, j+1)
			}
		}
	}
	for j, name := range result.Columns {
		if format != "csv" && !utf8.ValidString(name) {
			return fmt.Errorf("invalid UTF-8 in column name %d", j+1)
		}
	}

	if format == "json" {
		// Match query --json, including repeated column labels and empty results.
		rows := make([][]*string, len(result.Rows))
		for i, row := range result.Rows {
			rows[i] = make([]*string, len(row))
			for j := range row {
				if !result.IsNull(i, j) {
					rows[i][j] = &row[j]
				}
			}
		}
		return json.NewEncoder(out).Encode(map[string]any{
			"columns": result.Columns, "rows": rows, "row_count": len(rows), "truncated": result.Truncated,
		})
	}

	w := bufio.NewWriter(out)
	if format == "csv" {
		writeCSV(w, result)
	} else {
		writeMarkdown(w, result)
	}
	return w.Flush()
}

func writeCSV(w *bufio.Writer, result *db.QueryResult) {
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
	writeRow(-1, result.Columns)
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
