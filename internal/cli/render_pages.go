package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/rowdata"
	"github.com/lealencar/lazydb/internal/tui/components"
)

func (p printer) browseFile(ctx context.Context, in io.Reader, o options) int {
	src, err := rowdata.OpenPager(ctx, o.file, o.input, o.limit)
	if err != nil {
		return report(p.err, false, 2, err)
	}
	m := newPagedView(ctx, src, o)
	defer m.close()
	code := p.browseTerminal(ctx, in, "render", m)
	if m.err != nil {
		return report(p.err, false, 2, m.err)
	}
	return code
}

type pagedView struct {
	*renderView
	ctx       context.Context
	src       *rowdata.Pager
	mask      export.Mask
	columns   []string
	mu        sync.Mutex
	cancel    context.CancelFunc
	cancelled bool
	total     int
	term      string
	err       error
}

func newPagedView(ctx context.Context, src *rowdata.Pager, o options) *pagedView {
	return &pagedView{
		renderView: newRenderView(&db.QueryResult{}, o.input),
		ctx:        ctx, src: src, mask: o.mask, columns: o.stats.columns, total: -1,
	}
}

// Bubble Tea may return while a command is still running or queued. Cancel
// before waiting for the reader, and let a late command see only ctx.Err().
func (m *pagedView) close() {
	if m.cancel != nil {
		m.cancel()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.src.Close()
}

type pageRequest struct {
	row, col int
	term     string
	back     bool
}

type pageReady struct {
	pageRequest
	page rowdata.Page
	grid render.Grid
	miss bool
	err  error
}

type checkFile struct{}

func pollFile() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return checkFile{} })
}

func (m *pagedView) Init() tea.Cmd {
	return tea.Batch(pollFile(), m.load(pageRequest{}))
}

func (m *pagedView) load(req pageRequest) tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel, m.cancelled = cancel, false
	m.notice = "Loading rows…"
	if req.row == math.MaxInt {
		m.notice = "Finding last row…"
	}
	if req.term != "" {
		m.notice = "Searching…"
	}
	return func() tea.Msg {
		m.mu.Lock()
		defer m.mu.Unlock()
		result := pageReady{pageRequest: req}
		result.err = m.scan(ctx, &result)
		if result.err == nil && !result.miss {
			result.grid = render.NewGrid(result.page.Data)
		}
		return result
	}
}

// Search in display order, wrapping once. Keep one page and the original
// cursor instead of building a list of all matching cells.
func (m *pagedView) scan(ctx context.Context, r *pageReady) error {
	target := r.row
	needle := strings.ToLower(r.term)
	wrapped := false
	for {
		page, err := m.src.Read(ctx, target)
		if err != nil {
			return err
		}
		page.Data, err = m.mask.Apply(page.Data)
		if err != nil {
			return err
		}
		if len(m.columns) > 0 {
			page.Data, err = selectPageColumns(page.Data, m.columns)
			if err != nil {
				return err
			}
		}
		r.page = page
		if needle == "" {
			return nil
		}
		g := render.Grid{Data: page.Data}
		cols := len(page.Data.Columns)
		for j := range len(page.Data.Rows) * cols {
			if err := ctx.Err(); err != nil {
				return err
			}
			k := j
			if r.back {
				k = len(page.Data.Rows)*cols - 1 - j
			}
			row, col := page.Start+k/cols, k%cols
			after := row > r.row || row == r.row && col > r.col
			if r.back {
				after = row < r.row || row == r.row && col < r.col
			}
			if !wrapped && !after {
				continue
			}
			if wrapped && after {
				r.miss = true
				return nil
			}
			if strings.Contains(strings.ToLower(g.Field(k/cols, col)), needle) {
				r.row, r.col = row, col
				return nil
			}
		}
		if r.back {
			target = page.Start - 1
		} else {
			target = page.Start + len(page.Data.Rows)
		}
		if target < 0 || page.Total >= 0 && target >= page.Total {
			if wrapped || r.col < 0 {
				r.miss = true
				return nil
			}
			wrapped, target = true, 0
			if r.back {
				target = math.MaxInt
			}
		}
	}
}

func selectPageColumns(data *db.QueryResult, names []string) (*db.QueryResult, error) {
	out := &db.QueryResult{Truncated: data.Truncated}
	var indexes []int
	for i, name := range names {
		if slices.Contains(names[:i], name) {
			return nil, errors.New("supply distinct --column labels")
		}
		before := len(indexes)
		for j, label := range data.Columns {
			if name == label {
				indexes = append(indexes, j)
				out.Columns = append(out.Columns, label)
			}
		}
		if len(indexes) == before {
			return nil, fmt.Errorf("--column entry %d did not match a column", i+1)
		}
	}
	for i, row := range data.Rows {
		values := make([]string, len(indexes))
		nulls := make([]bool, len(indexes))
		for j, c := range indexes {
			values[j], nulls[j] = row[c], data.IsNull(i, c)
		}
		out.Rows = append(out.Rows, values)
		out.Nulls = append(out.Nulls, nulls)
	}
	return out, nil
}

func (m *pagedView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case checkFile:
		if err := m.src.Check(); err != nil {
			m.err = err
			return m, tea.Quit
		}
		return m, pollFile()
	case pageReady:
		m.cancel()
		m.cancel = nil
		if m.cancelled {
			m.notice = "Cancelled"
			return m, nil
		}
		if v.err != nil {
			m.err = v.err
			return m, tea.Quit
		}
		m.notice = ""
		m.total = v.page.Total
		if v.term != "" {
			m.term = v.term
		}
		if v.miss {
			m.notice = "No matches"
			m.grid.Data.Truncated = v.page.Data.Truncated
			return m, nil
		}
		m.grid.Grid, m.grid.RowOffset = v.grid, v.page.Start
		m.grid.Pin(m.pinned)
		m.grid.SetCursor(v.row-v.page.Start, v.col)
		return m, nil
	case tea.WindowSizeMsg:
		// Resize even during a long search.
	default:
		if m.cancel != nil {
			if k, ok := msg.(tea.KeyPressMsg); ok {
				switch k.String() {
				case "ctrl+c", "q":
					m.cancel()
					return m, tea.Quit
				case "esc":
					m.cancel()
					m.cancelled = true
					if len(m.grid.Data.Columns) == 0 {
						return m, tea.Quit
					}
				}
			}
			return m, nil
		}
	}
	// Viewer navigation and search must never load a neighboring page.
	if m.cell != nil {
		_, cmd := m.renderView.Update(msg)
		return m, cmd
	}
	if k, ok := msg.(tea.KeyPressMsg); ok && !m.grid.FindingField() {
		key := k.String()
		if m.input.Focused() {
			if key == "enter" {
				m.input.Blur()
				if term := m.input.Value(); term != "" {
					return m, m.load(pageRequest{term: term, col: -1})
				}
				m.term, m.notice = "", ""
				return m, nil
			}
		} else if m.width >= 24 && m.height >= 5 {
			if key == "y" {
				if err := m.src.Check(); err != nil {
					m.err = err
					return m, tea.Quit
				}
			}
			if handled, cmd := m.move(key); handled {
				return m, cmd
			}
		}
	}
	if w, ok := msg.(tea.MouseWheelMsg); ok && m.mouse && !m.input.Focused() && !m.grid.FindingField() &&
		m.width >= 24 && m.height >= 5 && w.X >= 0 && w.X < m.width && w.Y >= 1 && w.Y <= m.gridHeight() {
		key := map[tea.MouseButton]string{tea.MouseWheelDown: "down", tea.MouseWheelUp: "up", tea.MouseWheelLeft: "left", tea.MouseWheelRight: "right"}[w.Button]
		if handled, cmd := m.move(key); handled {
			return m, cmd
		}
	}
	_, cmd := m.renderView.Update(msg)
	return m, cmd
}

func (m *pagedView) move(key string) (bool, tea.Cmd) {
	row, col := m.grid.Cursor()
	base := m.grid.RowOffset
	target := base + row
	if m.grid.Detail() {
		switch key {
		case "left", "h":
			target--
		case "right", "l":
			target++
		default:
			return false, nil
		}
	} else {
		switch key {
		case "down", "j":
			target++
		case "up", "k":
			target--
		case "pgdown":
			target += max(1, m.grid.PageRows(m.gridHeight()))
		case "pgup":
			target -= max(1, m.grid.PageRows(m.gridHeight()))
		case "g", "home":
			target = 0
		case "G", "end":
			target = math.MaxInt
		case "n", "N":
			if m.term != "" {
				return true, m.load(pageRequest{row: target, col: col, term: m.term, back: key == "N"})
			}
			return false, nil
		case "esc":
			if m.term != "" {
				m.notice, m.term = "", ""
				return true, nil
			}
			return false, nil
		default:
			return false, nil
		}
	}
	if m.total >= 0 {
		target = min(target, m.total-1)
	}
	target = max(0, target)
	m.notice = ""
	if target >= base && target < base+len(m.grid.Data.Rows) || m.total == 0 {
		m.grid.SetCursor(target-base, col)
		return true, nil
	}
	return true, m.load(pageRequest{row: target, col: col})
}

func (m *pagedView) View() tea.View {
	return m.frame(m.pageHeader, m.pageStatus, m.pageHints)
}

func (m *pagedView) pageHeader() string {
	r, c := m.grid.Cursor()
	pos := fmt.Sprint(m.grid.RowOffset + min(r+1, len(m.grid.Data.Rows)))
	label := "paged"
	if m.total < 0 {
		label = "partial"
		pos += "/?"
	} else {
		pos += fmt.Sprintf("/%d", m.total)
	}
	if m.grid.Data.Truncated {
		label = "truncated"
	}
	if m.width >= 56 {
		label = m.format + "  " + label
		pos = fmt.Sprintf("row %s  ·  col %d/%d", pos, c+1, len(m.grid.Data.Columns))
	}
	return components.Bar(m.width, components.Title(label), pos)
}

func (m *pagedView) pageStatus() string {
	if m.term != "" && !m.input.Focused() && !m.grid.Detail() && m.notice == "" {
		r, c := m.grid.Cursor()
		if len(m.grid.Data.Rows) > 0 {
			return components.Bar(m.width, "/ "+render.Cell(m.term), m.grid.Field(r, c))
		}
	}
	return m.status()
}

func (m *pagedView) pageHints() string {
	if m.cancel != nil {
		return "esc cancel  q quit"
	}
	if m.grid.Detail() || m.input.Focused() {
		return m.hints()
	}
	if m.term != "" {
		return "n/N next/prev  esc clear  q quit"
	}
	if m.width < 57 {
		return "g/G  / find  q quit"
	}
	return "PgUp/Dn  g/G first/last  / find  enter row  P pin  y copy  q quit"
}
