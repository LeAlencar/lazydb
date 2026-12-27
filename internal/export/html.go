package export

import (
	"bufio"
	_ "embed"
	"fmt"
	"html/template"

	"github.com/lealencar/lazydb/internal/db"
)

//go:embed report.css
var reportCSS string

// Only text nodes receive user or database text. All markup and styles are static.
func writeHTMLHeader(w *bufio.Writer, title string) {
	if title == "" {
		title = "Query results"
	}
	writePageHeader(w, title, "")
}

func writePageHeader(w *bufio.Writer, title, extraCSS string) {
	title = template.HTMLEscapeString(title)
	w.WriteString(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'">
<title>`)
	w.WriteString(title)
	w.WriteString("</title>\n<style>\n")
	w.WriteString(reportCSS)
	w.WriteString(extraCSS)
	w.WriteString(`</style>
</head>
<body>
<main>
<header>
<p class="brand">lazydb report</p>
<h1 id="title" dir="auto">`)
	w.WriteString(title)
	w.WriteString(`</h1>
</header>
`)
}

func writeTableHeader(w *bufio.Writer, columns []string) {
	w.WriteString(`<div class="results" role="region" aria-label="Result rows" tabindex="0">
<table aria-labelledby="title" aria-describedby="summary">
`)
	writeTableColumns(w, columns)
}

func writeTableColumns(w *bufio.Writer, columns []string) {
	w.WriteString(`<thead><tr>`)
	for _, name := range columns {
		w.WriteString(`<th scope="col" dir="auto">`)
		w.WriteString(template.HTMLEscapeString(name))
		w.WriteString("</th>")
	}
	w.WriteString("</tr></thead>\n<tbody>\n")
}

func writeHTMLRows(w *bufio.Writer, result *db.QueryResult) {
	for i, row := range result.Rows {
		w.WriteString("<tr>")
		for j, value := range row {
			if result.IsNull(i, j) {
				w.WriteString(`<td><span class="null">SQL NULL</span></td>`)
			} else {
				w.WriteString(`<td dir="auto">`)
				w.WriteString(template.HTMLEscapeString(value))
				w.WriteString("</td>")
			}
		}
		w.WriteString("</tr>\n")
	}
}

func writeHTMLFooter(w *bufio.Writer, rows, columns int, truncated bool) {
	// Counts become known only at EOF. CSS presents them above the table.
	w.WriteString("</tbody>\n</table>\n</div>\n")
	fmt.Fprintf(w, `<p id="summary"><span>%d %s</span> <span>%d %s</span>`,
		rows, plural(rows, "row"), columns, plural(columns, "column"))
	if truncated {
		w.WriteString(` <strong>Truncated. More rows were available.</strong>`)
	}
	w.WriteString("</p>\n</main>\n</body>\n</html>\n")
}

func plural(n int, noun string) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}
