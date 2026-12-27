package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/rowdata"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/grid"
)

var ErrWatchSize = errors.New("result exceeds watch limits")

type watchModel struct {
	ctx               context.Context
	keys              []string
	interval, timeout time.Duration
	read              func(context.Context) (*db.QueryResult, error)

	width, height            int
	sql                      string
	review                   []string
	offset                   int
	paused, waiting, discard bool
	cancel                   context.CancelFunc

	frame   watchFrame
	grid    grid.Model
	last    time.Time
	failure string
}

type watchFrame struct {
	snapshot   *rowdata.Snapshot
	ids        []string
	table      render.Grid
	summary    string
	incomplete bool
}

type watchDue struct{}
type watchResult struct {
	frame   watchFrame
	failure string
}

// NewWatch starts in review mode. Only the terminal's Enter key can arm the
// first refresh. The SQL display and all later reads use the same input.
func NewWatch(ctx context.Context, sql string, keys []string, interval, timeout time.Duration, read func(context.Context) (*db.QueryResult, error)) *watchModel {
	return &watchModel{ctx: ctx, sql: sql, keys: keys, interval: interval, timeout: timeout, read: read}
}

func (m *watchModel) Init() tea.Cmd { return nil }

func (m *watchModel) start() tea.Cmd {
	if m.sql != "" || m.paused || m.waiting || m.cancel != nil || m.ctx.Err() != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(m.ctx, m.timeout)
	m.cancel = cancel
	read, previous, keys := m.read, m.frame.snapshot, m.keys
	return func() tea.Msg {
		defer cancel()
		data, err := read(ctx)
		if ctx.Err() != nil || err != nil {
			// Driver errors can quote SQL, credentials or returned data.
			switch {
			case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
				return watchResult{failure: "Refresh timed out"}
			case errors.Is(err, ErrWatchSize):
				return watchResult{failure: "Result too large, narrow the query"}
			default:
				return watchResult{failure: "Refresh failed, check connection and SQL"}
			}
		}
		frame, err := compareWatch(ctx, previous, data, keys)
		if ctx.Err() != nil {
			return watchResult{failure: "Refresh timed out"}
		}
		if err != nil {
			// Diff validation errors contain only positions and fixed text.
			return watchResult{failure: err.Error()}
		}
		return watchResult{frame: frame}
	}
}

// Keep one delay even when paused. A rapid pause/resume cannot skip the
// interval, start a second query, or leave a backlog of ticks.
func (m *watchModel) wait() tea.Cmd {
	m.waiting = true
	ctx, delay := m.ctx, m.interval
	return func() tea.Msg {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
			return watchDue{}
		case <-ctx.Done():
			return nil
		}
	}
}

func (m *watchModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if m.sql != "" && m.width >= 24 && m.height >= 6 {
			m.review, _ = render.SQL(m.sql, m.width, true, -1, 0)
			m.offset = min(m.offset, m.reviewEnd())
		}
	case tea.KeyPressMsg:
		switch key := msg.String(); {
		case key == "q" || key == "esc" || key == "ctrl+c":
			if m.cancel != nil {
				m.cancel()
			}
			return m, tea.Quit
		case m.sql != "":
			return m, m.reviewKey(key)
		case key == "p" || key == "space":
			m.paused = !m.paused
			if m.paused && m.cancel != nil {
				m.discard = true
				m.cancel()
			}
			return m, m.start()
		default:
			switch key {
			case "up", "down", "left", "right", "h", "j", "k", "l", "g", "G", "home", "end", "pgup", "pgdown", "enter":
				m.grid.Key(key, max(24, m.width), max(1, m.height-3))
			}
		}
	case watchDue:
		m.waiting = false
		return m, m.start()
	case watchResult:
		m.cancel = nil
		if !m.discard {
			m.failure = msg.failure
			if m.failure == "" {
				m.accept(msg.frame)
			}
		}
		m.discard = false
		return m, m.wait()
	}
	return m, nil
}

func (m *watchModel) accept(frame watchFrame) {
	row, col := m.grid.Cursor()
	next := -1
	if row < len(m.frame.ids) {
		next = slices.Index(frame.ids, m.frame.ids[row])
	}
	if next < 0 {
		// Once the selected key is gone, leave detail rather than silently
		// replacing its contents with a different record.
		m.grid = grid.Model{}
		next = row
	}
	m.grid.Grid = frame.table
	m.grid.SetCursor(next, col)
	m.frame, m.last = frame, time.Now()
}

func (m *watchModel) reviewEnd() int { return max(0, len(m.review)-(m.height-3)) }

func (m *watchModel) reviewKey(key string) tea.Cmd {
	if m.width < 24 || m.height < 6 {
		return nil
	}
	switch key {
	case "enter":
		m.sql, m.review = "", nil
		return m.start()
	case "up", "k":
		m.offset--
	case "down", "j":
		m.offset++
	case "pgup":
		m.offset -= m.height - 3
	case "pgdown":
		m.offset += m.height - 3
	case "home", "g":
		m.offset = 0
	case "end", "G":
		m.offset = m.reviewEnd()
	}
	m.offset = min(max(0, m.offset), m.reviewEnd())
	return nil
}

func (m *watchModel) View() tea.View {
	v := tea.View{AltScreen: true}
	w, h := m.width, m.height
	if w <= 0 || h <= 0 {
		return v
	}
	if w < 24 || h < 6 {
		v.Content = ansi.Truncate("Resize to 24 × 6 or q to quit", w, "…")
		return v
	}
	var header, status, body, hint string
	if m.sql != "" {
		header = components.Bar(w, components.Title("Review read-only SQL"), m.interval.String()+" delay")
		status = components.Bar(w, "Key  "+render.Cell(strings.Join(m.keys, ", ")), fmt.Sprintf("line %d/%d", m.offset+1, len(m.review)))
		body = strings.Join(m.review[m.offset:min(len(m.review), m.offset+h-3)], "\n")
		hint = "enter start  q cancel  ↑↓ scroll  pgup/pgdown page"
	} else {
		state, toggle, last := "Watch", "pause", "never"
		switch {
		case m.paused:
			state, toggle = "Paused", "resume"
		case m.cancel != nil:
			state = "Reading"
		case m.failure != "":
			state = "Retry"
		}
		if !m.last.IsZero() {
			last = m.last.Format("15:04:05")
			if w >= 48 {
				last = m.last.Format(time.DateTime)
			}
		}
		header = components.Bar(w, components.Title(state)+"  last "+last, m.interval.String()+" delay")
		summary := m.frame.summary
		if m.failure != "" {
			summary = m.failure
			if !m.last.IsZero() {
				summary = "Stale · " + summary
			}
		}
		if m.frame.incomplete {
			summary = "Incomplete · " + summary
		}
		status = components.Bar(w, summary, m.grid.Position())
		if m.frame.snapshot != nil {
			body = m.grid.View(w, h-3)
		}
		hint = "p " + toggle + "  q cancel  ↑↓←→ move  enter record"
		if m.grid.Detail() {
			hint = "p " + toggle + "  q cancel  ↑↓ scroll  enter grid"
		}
	}
	v.Content = strings.Join([]string{header, status, components.Surface(w, h-3, theme.Active.Bg, body), components.Bar(w, hint, "")}, "\n")
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		v.Content = ansi.Strip(v.Content)
	}
	return v
}

func compareWatch(ctx context.Context, previous *rowdata.Snapshot, data *db.QueryResult, keys []string) (watchFrame, error) {
	var current *rowdata.Snapshot
	var d *rowdata.Diff
	var err error
	if previous == nil {
		current, err = rowdata.NewSnapshot(ctx, data, keys)
	} else {
		current, d, err = previous.Next(ctx, data)
	}
	if err != nil {
		return watchFrame{}, err
	}
	frame := watchFrame{snapshot: current, incomplete: current.Truncated, summary: "Baseline · " + data.Summary()}
	table := &db.QueryResult{Columns: []string{"Change"}}
	for _, label := range current.Columns {
		if slices.Contains(keys, label) {
			label += " (key)"
		}
		table.Columns = append(table.Columns, label)
	}
	// Annotate the current rows in query order. Append absent keys for one
	// refresh only. No display strings or removed rows enter the next index.
	kinds := make(map[string]string)
	changes := make(map[string]rowdata.Change)
	if d != nil {
		frame.incomplete = d.Truncated
		frame.summary = fmt.Sprintf("%d new · %d changed · %d removed · %d same", len(d.Inserted), len(d.Changed), len(d.Removed), d.UnchangedCount)
		if d.Truncated {
			frame.summary = fmt.Sprintf("%d unmatched · ", len(d.UnmatchedBefore)+len(d.UnmatchedAfter)) + frame.summary
		}
		for _, row := range d.Inserted {
			kinds[current.Key(row)] = "+ new"
		}
		for _, row := range d.UnmatchedAfter {
			kinds[current.Key(row)] = "? now"
		}
		for _, change := range d.Changed {
			id := current.Key(change.After)
			kinds[id], changes[id] = "~ edit", change
		}
	}
	value := func(v *string) string {
		if v == nil {
			return "NULL"
		}
		return strconv.Quote(*v)
	}
	var highlights [][]bool
	add := func(row rowdata.Row, kind string) {
		id := current.Key(row)
		if kind == "" {
			kind = kinds[id]
			if kind == "" {
				kind = "·"
			}
		}
		cells := make([]string, len(row)+1)
		nulls := make([]bool, len(cells))
		marked := make([]bool, len(cells))
		cells[0] = kind
		marked[0] = kind == "+ new" || kind == "~ edit"
		for c, v := range row {
			cells[c+1] = value(v)
			nulls[c+1] = v == nil
			marked[c+1] = kind == "+ new"
		}
		change := changes[id]
		for _, c := range change.Columns {
			cells[c+1] = "~ " + cells[c+1] + " ← " + value(change.Before[c])
			nulls[c+1], marked[c+1] = false, true
		}
		table.Rows = append(table.Rows, cells)
		table.Nulls = append(table.Nulls, nulls)
		highlights = append(highlights, marked)
		frame.ids = append(frame.ids, id)
	}
	for _, row := range current.Rows {
		add(row, "")
	}
	if d != nil {
		for _, row := range d.Removed {
			add(row, "- gone")
		}
		for _, row := range d.UnmatchedBefore {
			add(row, "? prev")
		}
	}
	frame.table = render.NewGrid(table)
	frame.table.Highlight = func(row, col int) bool { return highlights[row][col] }
	frame.table.Pin(0)
	return frame, nil
}
