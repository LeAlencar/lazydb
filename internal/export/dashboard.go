package export

import (
	"bufio"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"os"

	"github.com/lealencar/lazydb/internal/chart"
	"github.com/lealencar/lazydb/internal/db"
)

// DashboardSection reads one bounded, masked result on demand. A section's
// result is released before the next read starts.
type DashboardSection struct {
	Name, Report string
	Limit        int
	Chart        *chart.Spec
	Metric       bool
	Read         func(context.Context) (*db.QueryResult, error)
}

type SectionSummary struct {
	Name      string `json:"name"`
	Report    string `json:"report"`
	Limit     int    `json:"limit"`
	RowCount  int    `json:"row_count"`
	Complete  bool   `json:"complete"`
	Truncated bool   `json:"truncated"`
}

type DashboardSummary struct {
	Files          []string         `json:"files"`
	Complete       bool             `json:"complete"`
	SharedSnapshot bool             `json:"shared_snapshot"`
	Sections       []SectionSummary `json:"sections"`
}

//go:embed dashboard.css
var dashboardCSS string

// Dashboard reserves a private file before any query. Never forward driver
// errors, which can include SQL or bound values, to the receipt or stderr.
func Dashboard(ctx context.Context, path, title string, sections []DashboardSection) (summary DashboardSummary, err error) {
	if err := ctx.Err(); err != nil {
		return DashboardSummary{}, err
	}
	f, err := createPrivate(nil, path)
	if errors.Is(err, os.ErrExist) {
		return DashboardSummary{}, errors.New("dashboard destination already exists")
	}
	if err != nil {
		return DashboardSummary{}, errors.New("cannot create dashboard destination")
	}
	defer func() {
		if closeErr := f.Close(); err == nil && closeErr != nil {
			err = errors.New("cannot close dashboard destination")
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			summary = DashboardSummary{}
			if f.discard() != nil {
				err = errors.Join(err, errors.New("could not clean up dashboard destination"))
			}
		}
	}()
	w := bufio.NewWriter(f)
	writeDashboardHeader(w, title, sections, nil)
	summary.Files = []string{path}
	summary.Complete = true
	for i, s := range sections {
		if err := ctx.Err(); err != nil {
			return DashboardSummary{}, err
		}
		result, err := s.write(ctx, w, i+1)
		if err != nil {
			return DashboardSummary{}, err
		}
		summary.Sections = append(summary.Sections, result)
		summary.Complete = summary.Complete && result.Complete
		if w.Flush() != nil {
			return DashboardSummary{}, errors.New("cannot write dashboard")
		}
	}
	w.WriteString("</main>\n</body>\n</html>\n")
	if w.Flush() != nil {
		return DashboardSummary{}, errors.New("cannot write dashboard")
	}
	return summary, nil
}

func writeDashboardHeader(w *bufio.Writer, title string, sections []DashboardSection, theme *ReportTheme) {
	writePageHeader(w, title, dashboardCSS, theme)
	w.WriteString(`<p>` + PackageTiming + `</p>
<nav id="contents" tabindex="-1" aria-label="Dashboard sections"><ol>`)
	for i, s := range sections {
		fmt.Fprintf(w, `<li><a href="#section-%d" dir="auto">%s</a></li>`, i+1, template.HTMLEscapeString(s.Name))
	}
	w.WriteString("</ol></nav>\n")
}

func (s DashboardSection) write(ctx context.Context, w *bufio.Writer, index int) (SectionSummary, error) {
	data, err := s.Read(ctx)
	if err != nil {
		return SectionSummary{}, fmt.Errorf("section %d failed, check the saved read-only query, mask and result limits", index)
	}
	return s.writePanel(ctx, w, index, data, nil)
}

func (s DashboardSection) writePanel(ctx context.Context, w *bufio.Writer, index int, data *db.QueryResult, theme *ReportTheme) (SectionSummary, error) {
	if err := ctx.Err(); err != nil {
		return SectionSummary{}, err
	}
	if s.Metric && (len(data.Rows) != 1 || len(data.Columns) != 1 || data.Truncated) {
		return SectionSummary{}, fmt.Errorf("section %d metric must return exactly one row and one column", index)
	}
	result := SectionSummary{Name: s.Name, Report: s.Report, Limit: s.Limit, RowCount: len(data.Rows), Complete: !data.Truncated, Truncated: data.Truncated}
	id := fmt.Sprintf("section-%d", index)
	countID := id + "-count"
	class := "panel"
	if s.Metric {
		class += " metric"
	}
	fmt.Fprintf(w, `<section class="%s" aria-labelledby="%s"><h2 id="%s" tabindex="-1" dir="auto">%s</h2>`, class, id, id, template.HTMLEscapeString(s.Name))
	fmt.Fprintf(w, `<p id="%s">%s`, countID, db.RowCountLabel(result.RowCount))
	if result.Truncated {
		w.WriteString(` · <strong>Truncated. More rows were available.</strong>`)
	}
	w.WriteString("</p>\n")
	if s.Chart != nil {
		plot, err := chart.New(*s.Chart, data)
		if err != nil {
			return SectionSummary{}, fmt.Errorf("section %d: %w", index, err)
		}
		plot.HTML(w)
	}
	fmt.Fprintf(w, `<div class="results" role="region" aria-labelledby="%s" tabindex="0">
<table aria-labelledby="%s" aria-describedby="%s">
`, id, id, countID)
	writeTableColumns(w, data.Columns)
	writeHTMLRows(w, data, theme)
	w.WriteString(`</tbody></table></div>
<a href="#contents">Back to sections</a>
</section>
`)
	return result, ctx.Err()
}
