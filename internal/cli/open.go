package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/analysis"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/spf13/pflag"
)

var errOpenUsage = errors.New("use lazydb open ID in a terminal or lazydb open ID --json for metadata only")

func (o options) openAnalysis(ctx context.Context, f *pflag.FlagSet, duplicate string, in io.Reader, p printer) int {
	metadata := o.json || o.format == "json"
	invalid := duplicate != "" || f.NArg() != 2 || f.Changed("format") && o.format != "json" || f.Changed("json") && !o.json
	f.Visit(func(flag *pflag.Flag) {
		if flag.Name != "json" && flag.Name != "format" {
			invalid = true
		}
	})
	if invalid || !metadata && !isTerminal(p.out) {
		return report(p.err, p.machine, 2, errOpenUsage)
	}
	meta, data, err := analysis.Read(ctx, f.Arg(1))
	if err != nil {
		return analysisFailure(ctx, p, err)
	}
	p.audit.Result(meta.RowCount, meta.Truncated)
	if metadata {
		return output(p.out, p.err, meta)
	}
	return p.browseTerminal(ctx, in, "open", newAnalysisView(meta, data))
}

// Keep the existing grid, record view, search and copy source together.
// Only the authenticated snapshot reaches the viewer.
type analysisView struct {
	*renderView
	meta  analysis.Metadata
	times []string
}

func newAnalysisView(meta analysis.Metadata, data *db.QueryResult) *analysisView {
	return &analysisView{renderView: newRenderView(data, "analysis"), meta: meta}
}

func (m *analysisView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if size, ok := msg.(tea.WindowSizeMsg); ok {
		// Put times below the grid. Mouse coordinates stay relative to
		// the same header, and navigation sees the actual viewport height.
		m.times = m.timestamps(size.Width, size.Height)
		size.Height -= len(m.times)
		msg = size
	}
	_, cmd := m.renderView.Update(msg)
	return m, cmd
}

func (m *analysisView) timestamps(w, h int) []string {
	if w < 24 || h < 6 {
		return nil
	}
	start, end := m.meta.CapturedAt.UTC(), m.meta.ExpiresAt.UTC()
	full := "Captured " + start.Format(time.RFC3339) + "  ·  Expires " + end.Format(time.RFC3339)
	if ansi.StringWidth(full) <= w-2 {
		return []string{full}
	}
	if h < 7 {
		return nil
	}
	if w >= 31 {
		return []string{"Captured " + start.Format(time.RFC3339), "Expires  " + end.Format(time.RFC3339)}
	}
	const short = "02 Jan 15:04Z"
	return []string{"Captured " + start.Format(short), "Expires  " + end.Format(short)}
}

func (m *analysisView) savedHeader() string {
	state := components.Title("Complete")
	if m.meta.Truncated {
		state = lipgloss.NewStyle().Bold(theme.Bold).Foreground(theme.Active.Warning).Render("PARTIAL")
	}
	r, c := m.grid.Cursor()
	pos := fmt.Sprintf("%d/%d", min(r+1, m.meta.RowCount), m.meta.RowCount)
	if ansi.StringWidth(state+pos)+4 > m.width {
		pos = db.RowCountLabel(m.meta.RowCount)
	}
	detail := fmt.Sprintf("row %s  ·  col %d/%d", pos, c+1, m.meta.ColumnCount)
	if m.grid.Detail() {
		detail = "Record  " + detail
	}
	masks := "no masks"
	if n := len(m.meta.MaskedColumns); n > 0 {
		masks = fmt.Sprintf("masked %v", m.meta.MaskedColumns)
		if ansi.StringWidth(state+"  "+masks+pos)+4 > m.width {
			masks = fmt.Sprintf("%d masked", n)
		}
	}
	left := state + "  " + masks
	if ansi.StringWidth(left+pos)+4 > m.width {
		left = state
	}
	if ansi.StringWidth(left+detail)+4 <= m.width {
		pos = detail
	}
	if label := "Saved analysis  " + left; ansi.StringWidth(label+pos)+4 <= m.width {
		left = label
	}
	return components.Bar(m.width, left, pos)
}

func (m *analysisView) savedStatus() string {
	lines := []string{m.status()}
	for _, stamp := range m.times {
		lines = append(lines, components.Bar(m.width, components.Muted(stamp), ""))
	}
	return strings.Join(lines, "\n")
}

func (m *analysisView) View() tea.View {
	return m.frame(m.savedHeader, m.savedStatus, m.hints)
}
