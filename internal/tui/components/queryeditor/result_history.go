package queryeditor

import (
	"fmt"
	"slices"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/grid"
)

const (
	maxResults     = 8
	maxResultBytes = 16 << 20
)

// Budget the text plus conservative allowances for the 64-bit Go headers,
// measured widths, row slices and NULL/binary bitmaps. Apply this estimate
// only to retention. A single in-flight result may be larger.
func resultBytes(data *db.QueryResult, query string) int64 {
	const (
		fixed   = 512 // resultSet and QueryResult
		column  = 48  // name header, numeric flag and two width arrays
		rowSlot = 96  // value, NULL and binary slice headers
		cell    = 24  // string header, NULL and binary flags
	)
	n := fixed + int64(len(query)) + int64(len(data.Command))
	n += column*int64(cap(data.Columns)) + rowSlot*int64(cap(data.Rows))
	for _, name := range data.Columns {
		n += int64(len(name))
	}
	for _, row := range data.Rows {
		n += cell * int64(cap(row))
		for _, value := range row {
			n += int64(len(value))
		}
		if n > maxResultBytes {
			break
		}
	}
	return n
}

// AddBatch runs on the event loop. Only the final successful reply can
// certify a result and its truncation flag. Use the SQL sent to the driver,
// since the user can keep editing the draft while rows arrive.
func (m *Model) AddBatch(query string, batch render.Grid, more bool) {
	if m.partial {
		m.results.AppendBatch(batch, m.browsing)
	} else {
		m.resultSet = &resultSet{results: grid.Model{Grid: batch}, query: query}
		m.browsing = false
	}
	m.err, m.marker = "", render.SQLMarker{}
	m.loading, m.partial = more, more
	if !more {
		m.origin = nil
	}
	m.results.Partial = more
	r := m.resultSet
	if more || r.results.Data == nil || len(r.results.Data.Columns) == 0 {
		return
	}
	r.bytes = resultBytes(r.results.Data, r.query)
	if r.bytes > maxResultBytes {
		return // Usable until replaced, without evicting previous results.
	}

	// Keep the newest suffix that fits, even when running from an older
	// result. Delete clears the discarded pointers in the backing array.
	m.recent = append(m.recent, r)
	var total int64
	for i := len(m.recent) - 1; i >= 0; i-- {
		total += m.recent[i].bytes
		if total > maxResultBytes || len(m.recent)-i > maxResults {
			m.recent = slices.Delete(m.recent, 0, i+1)
			break
		}
	}
}

func (m *Model) ClearResults() {
	m.pending = nil
	m.resultSet, m.recent = &resultSet{}, nil
	m.browsing, m.loading, m.partial = false, false, false
	m.clearDiagnostic()
	m.notice = ""
}

func (m Model) ResultSQL() string {
	if m.Results() == nil {
		return ""
	}
	return m.resultSet.query
}

func (m Model) CanSwitchResults() bool {
	if m.loading || m.menu != nil || len(m.recent) == 0 {
		return false
	}
	return len(m.recent) > 1 || m.recent[0] != m.resultSet
}

func (m Model) CanCompareResults() bool {
	return len(m.recent) >= 2 && m.CanSwitchResults()
}

// ComparisonResults borrows completed grids in history order. Callers must
// leave the rows untouched and release them when the connection changes.
func (m Model) ComparisonResults() []QueryResultMsg {
	if !m.CanCompareResults() {
		return nil
	}
	return m.RetainedResults()
}

// PartialResult reports an unfinished grid without exposing provisional rows.
func (m Model) PartialResult() bool { return m.partial }

// RetainedResults borrows only completed, budgeted runs, even when a draft
// has a single result. A new in-flight grid is never a retained run.
func (m Model) RetainedResults() []QueryResultMsg {
	results := make([]QueryResultMsg, len(m.recent))
	for i, r := range m.recent {
		results[i] = QueryResultMsg{Query: r.query, Result: r.results.Data}
	}
	return results
}

// MoveResult preserves editor focus and the textarea, including its selection.
// After an error, cancellation or uncached result, step back from the end.
func (m *Model) MoveResult(delta int) bool {
	if !m.CanSwitchResults() {
		return false
	}
	i := slices.Index(m.recent, m.resultSet)
	if i < 0 {
		i = len(m.recent)
	}
	i += delta
	if i < 0 || i >= len(m.recent) {
		return false
	}
	m.resultSet = m.recent[i]
	m.clearDiagnostic()
	m.notice = ""
	return true
}

func (m Model) resultLabel(label, hint string) string {
	r := m.resultSet
	width := m.ResultWidth() + 1
	if r.bytes > maxResultBytes {
		label += " live only"
	} else if i := slices.Index(m.recent, r); i >= 0 && len(m.recent) > 1 {
		label += fmt.Sprintf(" %d/%d", i+1, len(m.recent))
	}
	summary := render.Cell(r.results.Data.Summary())
	if r.results.Data.Truncated && ansi.StringWidth(label+summary)+7 > width {
		compact := fmt.Sprintf("  %d · truncated", len(r.results.Data.Rows))
		if ansi.StringWidth(label+compact) > width-2 {
			compact = " truncated"
		}
		return label + components.Muted(compact)
	}
	// Keep navigation beside the result count, leaving the editor's
	// keyboard hints in place. Truncation takes priority on narrow screens.
	if m.CanSwitchResults() && ansi.StringWidth(label+summary)+12 <= width {
		label += "  " + components.Muted("F8/F9")
	}
	separator := "·  "
	if ansi.StringWidth(label+summary)+7 > width {
		separator = ""
	}
	label += "  " + components.Muted(separator+summary)
	// Show the source when the draft no longer describes this grid. Keep
	// the row/column hint and bound work per frame, even for large queries.
	room := width - ansi.StringWidth(label+hint) - 7
	if !m.focusMode && room >= 10 && r.query != "" && r.query != m.listing.key.source {
		preview := render.Cell(fmt.Sprintf("%.256s", r.query))
		label += "   " + components.Muted(ansi.Truncate(preview, room, "…"))
	}
	return label
}
