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

// Keep the original grid, including its selection, measured widths and open
// record. Switching results never copies rows or rebuilds a grid.
type resultSet struct {
	grid.Model
	query string
	bytes int64
}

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
		m.results = &resultSet{Model: grid.Model{Grid: batch}, query: query}
		m.browsing = false
	}
	m.err = ""
	m.loading, m.partial = more, more
	r := m.results
	if more || r.Data == nil || len(r.Data.Columns) == 0 {
		return
	}
	r.bytes = resultBytes(r.Data, r.query)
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
	m.results, m.recent = &resultSet{}, nil
	m.browsing, m.loading, m.partial = false, false, false
	m.err, m.notice = "", ""
}

func (m Model) ResultSQL() string {
	if m.Results() == nil {
		return ""
	}
	return m.results.query
}

func (m Model) CanSwitchResults() bool {
	if m.loading || m.menu != nil || len(m.recent) == 0 {
		return false
	}
	return len(m.recent) > 1 || m.recent[0] != m.results
}

// MoveResult preserves editor focus and the textarea, including its selection.
// After an error, cancellation or uncached result, step back from the end.
func (m *Model) MoveResult(delta int) bool {
	if !m.CanSwitchResults() {
		return false
	}
	i := slices.Index(m.recent, m.results)
	if i < 0 {
		i = len(m.recent)
	}
	i += delta
	if i < 0 || i >= len(m.recent) {
		return false
	}
	m.results = m.recent[i]
	m.err, m.notice = "", ""
	return true
}

func (m Model) resultLabel(label, hint string) string {
	r := m.results
	if r.bytes > maxResultBytes {
		label += " · live only"
	} else if i := slices.Index(m.recent, r); i >= 0 && len(m.recent) > 1 {
		label += fmt.Sprintf(" %d/%d", i+1, len(m.recent))
	}
	summary := render.Cell(r.Data.Summary())
	if r.Data.Truncated && ansi.StringWidth(label+summary)+7 > m.width {
		compact := fmt.Sprintf("  %d · truncated", len(r.Data.Rows))
		if ansi.StringWidth(label+compact) > m.width-2 {
			compact = " truncated"
		}
		return label + components.Muted(compact)
	}
	label += "  " + components.Muted("·  "+summary)
	// Show the source when the draft no longer describes this grid. Keep
	// the row/column hint and bound work per frame, even for large queries.
	room := m.width - ansi.StringWidth(label+hint) - 7
	if room >= 10 && r.query != "" && r.query != m.listing.key.source {
		preview := render.Cell(fmt.Sprintf("%.256s", r.query))
		label += "   " + components.Muted(ansi.Truncate(preview, room, "…"))
	}
	return label
}
