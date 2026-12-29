package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func checkRows(ctx context.Context, dir string, rows int) error {
	csv, err := os.Open(filepath.Join(dir, "rows.csv"))
	if err != nil {
		return err
	}
	defer csv.Close()
	html, err := os.Open(filepath.Join(dir, "rows.html"))
	if err != nil {
		return err
	}
	defer html.Close()
	return compareRows(ctx, csv, html, rows)
}

// This fixture has no embedded newlines or quotes. Match the writers' exact
// lines with bounded scanners, even if a damaged file loses its delimiters.
func compareRows(ctx context.Context, csvFile, htmlFile io.Reader, rows int) error {
	csv, html := bufio.NewScanner(csvFile), bufio.NewScanner(htmlFile)
	if !csv.Scan() || csv.Text() != `"id","token","contact"` {
		return errors.New("missing CSV header")
	}
	const header = `<thead><tr><th scope="col" dir="auto">id</th><th scope="col" dir="auto">token</th><th scope="col" dir="auto">contact</th></tr></thead>`
	for html.Scan() {
		line := html.Text()
		if line == header {
			break
		}
		if strings.Contains(line, "<tr") || strings.Contains(line, "private-") {
			return errors.New("unexpected HTML content before header")
		}
	}
	if !html.Scan() || html.Text() != "<tbody>" {
		return errors.New("missing HTML table header")
	}
	for n := 1; n <= rows; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !csv.Scan() || !html.Scan() {
			return fmt.Errorf("missing record %d", n)
		}
		id := strconv.Itoa(n)
		token, prefix := strings.CutPrefix(csv.Text(), `"`+id+`","`)
		token, suffix := strings.CutSuffix(token, `","[REDACTED]"`)
		if !prefix || !suffix || len(token) != 16 || strings.Trim(token, "0123456789ABCDEF") != "" {
			return fmt.Errorf("unexpected CSV record %d", n)
		}
		want := `<tr><td dir="auto">` + id + `</td><td dir="auto">` + token + `</td><td dir="auto">[REDACTED]</td></tr>`
		if html.Text() != want {
			return fmt.Errorf("HTML differs from CSV at record %d", n)
		}
	}
	for _, want := range []string{
		"</tbody>", "</table>", "</div>",
		fmt.Sprintf(`<p id="summary"><span>%d rows</span> <span>3 columns</span></p>`, rows),
		"</main>", "</body>", "</html>",
	} {
		if !html.Scan() || html.Text() != want {
			return errors.New("unexpected HTML count or footer")
		}
	}
	if csv.Scan() || html.Scan() {
		return errors.New("unexpected trailing records")
	}
	return errors.Join(csv.Err(), html.Err())
}
