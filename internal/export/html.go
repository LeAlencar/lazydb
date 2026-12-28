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

//go:embed report_theme.css
var themeCSS string

func (t *ReportTheme) language() string {
	if t == nil || t.locale.language == "" {
		return "en"
	}
	return t.locale.language
}

// Only escaped text, validated colors and a re-encoded PNG can vary.
func writeHTMLHeader(w *bufio.Writer, title string, theme *ReportTheme) {
	if title == "" && theme != nil {
		title = theme.title
	}
	if title == "" {
		title = "Query results"
		if theme.language() == "pt-BR" {
			title = "Resultados da consulta"
		}
	}
	writePageHeader(w, title, "", theme)
}

func writePageHeader(w *bufio.Writer, title, extraCSS string, theme *ReportTheme) {
	title = template.HTMLEscapeString(title)
	w.WriteString(`<!doctype html>
<html lang="` + theme.language() + `">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'`)
	if theme != nil && theme.logoPNG != "" {
		w.WriteString(`; img-src data:`)
	}
	w.WriteString(`">
<title>`)
	w.WriteString(title)
	w.WriteString("</title>\n<style>\n")
	w.WriteString(reportCSS)
	w.WriteString(extraCSS)
	if theme != nil {
		fmt.Fprintf(w, ":root { --primary: %s; --on-primary: %s; --accent: %s; }\n", theme.primary, theme.onPrimary, theme.accent)
		w.WriteString(themeCSS)
	}
	w.WriteString(`</style>
</head>
<body>
<main>
<header>
`)
	if theme == nil {
		w.WriteString("<p class=\"brand\">lazydb report</p>\n")
	} else if theme.brand != "" || theme.logoPNG != "" {
		w.WriteString(`<div class="identity">`)
		if theme.logoPNG != "" {
			fmt.Fprintf(w, `<img alt="" src="data:image/png;base64,%s">`, theme.logoPNG)
		}
		if theme.brand != "" {
			fmt.Fprintf(w, `<span dir="auto">%s</span>`, template.HTMLEscapeString(theme.brand))
		}
		w.WriteString("</div>\n")
	}
	w.WriteString(`<h1 id="title" dir="auto">`)
	w.WriteString(title)
	w.WriteString("</h1>\n")
	if theme != nil && theme.subtitle != "" {
		fmt.Fprintf(w, `<p class="subtitle" dir="auto">%s</p>`+"\n", template.HTMLEscapeString(theme.subtitle))
	}
	w.WriteString(`</header>
`)
}

func writeTableHeader(w *bufio.Writer, columns []string, theme *ReportTheme) {
	label := "Result rows"
	if theme.language() == "pt-BR" {
		label = "Linhas do resultado"
	}
	w.WriteString(`<div class="results" role="region" aria-label="` + label + `" tabindex="0">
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

func writeHTMLRows(w *bufio.Writer, result *db.QueryResult, theme *ReportTheme) {
	for i, row := range result.Rows {
		w.WriteString("<tr>")
		for j, value := range row {
			if result.IsNull(i, j) {
				w.WriteString(`<td><span class="null">SQL NULL</span></td>`)
			} else {
				if theme != nil && len(theme.locale.columns) != 0 && !result.IsBinary(i, j) {
					value = theme.locale.display(result.Columns[j], value)
				}
				w.WriteString(`<td dir="auto">`)
				w.WriteString(template.HTMLEscapeString(value))
				w.WriteString("</td>")
			}
		}
		w.WriteString("</tr>\n")
	}
}

func writeHTMLFooter(w *bufio.Writer, rows, columns int, truncated bool, theme *ReportTheme) {
	// Counts become known only at EOF. CSS presents them above the table.
	w.WriteString("</tbody>\n</table>\n</div>\n")
	row, column, warning := "row", "column", "Truncated. More rows were available."
	if theme.language() == "pt-BR" {
		row, column, warning = "linha", "coluna", "Resultado truncado. Havia mais linhas disponíveis."
	}
	fmt.Fprintf(w, `<p id="summary"><span>%d %s</span> <span>%d %s</span>`,
		rows, plural(rows, row), columns, plural(columns, column))
	if truncated {
		w.WriteString(` <strong>` + warning + `</strong>`)
	}
	w.WriteString("</p>\n")
	if theme != nil && theme.footer != "" {
		fmt.Fprintf(w, `<footer dir="auto">%s</footer>`+"\n", template.HTMLEscapeString(theme.footer))
	}
	w.WriteString("</main>\n</body>\n</html>\n")
}

func plural(n int, noun string) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}
