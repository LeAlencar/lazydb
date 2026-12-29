package tui

import (
	"context"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

// The dialog borrows a source but owns its field cursor. Only format cells
// in the visible window, in particular when a row has large text columns.
type quickLook struct {
	kind, status, summary, note string
	count                       int
	field                       func(int) (string, string)
	projection                  *render.Projection
	catalog                     *db.CatalogCache
	picker                      *switcher
}

func (m Model) looking() bool { return m.dialog != nil && m.dialog.look != nil }

func (m *Model) openQuickLook(key string) bool {
	if key == "space" && m.sidebar.Filtering() || key == "f2" && m.activePanel != panelSidebar {
		return false
	}
	if m.activePanel == panelSidebar {
		m.lookAtTable()
		return true
	}
	g := m.columnGrid()
	if g == nil || g.Detail() {
		return false
	}
	row, col := g.Cursor()
	q := &quickLook{kind: "SQL row", projection: g.Projection(), count: g.ColumnCount()}
	if m.activePanel == panelMain {
		q.kind = fmt.Sprintf("Page %d", m.tableview.CurrentPage()+1)
	}
	d := &dialog{look: q, data: g.Data, row: row, offset: max(0, g.ColumnPosition(col))}
	m.dialog = d
	q.summary = quickLookCount(q.count, "field", len(g.Data.Columns)-q.count)
	q.field = func(i int) (string, string) {
		c := g.SourceColumn(i)
		name := render.Cell(g.Data.Columns[c])
		if name == "" {
			name = "(unnamed)"
		}
		return fmt.Sprintf("#%d %s", c+1, name), g.Field(row, c)
	}
	return true
}

func quickLookCount(shown int, unit string, hidden int) string {
	if hidden > 0 {
		return fmt.Sprintf("%d visible · %d hidden", shown, hidden)
	}
	if shown != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", shown, unit)
}

func (m *Model) lookAtTable() {
	q := &quickLook{kind: "Table", catalog: m.catalog}
	d := &dialog{look: q, title: "Explorer"}
	m.dialog = d
	obj, ok := m.focusedObject()
	if !ok {
		q.status, q.note = "Unavailable", "Select a table or view"
		return
	}
	if obj.IsView {
		q.kind = "View"
	}
	d.schema, d.table = obj.Schema, obj.Name
	d.title = obj.Schema + "." + obj.Name
	var cols []db.ColumnInfo
	if m.catalog != nil {
		cols, _ = m.catalog.CachedColumns(obj.Schema, obj.Name)
	}
	target := sidebar.TableSelectedMsg{Schema: obj.Schema, Table: obj.Name}
	q.status = "Cached"
	if target == m.currentTable() {
		g, _ := m.tableview.Record()
		if g.Data != nil {
			if len(cols) == 0 {
				cols = m.tableview.LoadedColumns()
			}
			cols = q.projectColumns(cols, g.Data.Columns, g.ColumnOrder(), true)
		} else if m.tableview.Blocked() {
			q.status, q.note = "Unavailable", "Table page unavailable"
			return
		}
	} else {
		// A table we just left may still have an F7 layout in the trail.
		for i := len(m.back) - 1; i >= 0; i-- {
			if m.back[i].target == target {
				if p := m.back[i].view.Projection; p != nil {
					names, order := p.Snapshot()
					cols = q.projectColumns(cols, names, order, false)
				}
				break
			}
		}
	}
	if len(cols) == 0 {
		q.status, q.note = "Unavailable", "No cached columns"
		return
	}
	q.count = len(cols)
	if q.summary == "" {
		q.summary = quickLookCount(q.count, "column", 0)
	}
	q.field = func(i int) (string, string) {
		c := cols[i]
		detail := render.Cell(c.DataType)
		if detail == "" {
			detail = "—"
		}
		if c.IsPrimary {
			detail = "PK · " + detail
		} else if c.IsNullable {
			detail += " · nullable"
		}
		return render.Cell(c.Name), detail
	}
}

// SELECT * can omit catalog fields. Follow F7 order by exact name, never by
// catalog ordinal. A history entry alone cannot vouch for a stale name.
func (q *quickLook) projectColumns(cols []db.ColumnInfo, names []string, order []render.Column, loaded bool) []db.ColumnInfo {
	byName := make(map[string]db.ColumnInfo, len(cols))
	for _, c := range cols {
		byName[c.Name] = c
	}
	var visible []db.ColumnInfo
	hidden := 0
	for _, slot := range order {
		if slot.Hidden {
			hidden++
			continue
		}
		name := names[slot.Index]
		c, found := byName[name]
		if !found {
			q.status = "Partial"
			if !loaded {
				continue
			}
			c.Name = name
		}
		visible = append(visible, c)
	}
	q.summary = quickLookCount(len(visible), "column", hidden)
	return visible
}

// Keep the picker and its filter alive under the dialog. Read only the
// selected local definition, never a profile, SQL sample or bound value.
type quickLookReport struct {
	owner  *dialog
	params []reporttemplate.Parameter
	failed bool
}

func (m *Model) lookAtReport(name string) tea.Cmd {
	ctx, cancel := context.WithCancel(m.session)
	q := &quickLook{kind: "Report", status: "Offline", note: "Reading template…", picker: m.picker}
	d := &dialog{title: name, look: q, cancel: cancel}
	m.dialog = d
	return request(ctx, 5*time.Second, func(ctx context.Context) tea.Msg {
		msg := quickLookReport{owner: d, failed: true}
		if ctx.Err() == nil {
			if t, err := reporttemplate.Load(name); err == nil {
				msg.params, msg.failed = t.Parameters, false
			}
		}
		return msg
	})
}

func (m *Model) finishQuickLookReport(msg quickLookReport) {
	d := m.dialog
	if d == nil || d != msg.owner {
		return
	}
	d.cancel()
	d.cancel = nil
	q := d.look
	if msg.failed {
		q.status, q.note = "Unavailable", "Check the local template"
		return
	}
	q.count, q.note = len(msg.params), ""
	if q.count == 0 {
		q.note = "No parameters required"
	}
	q.summary = quickLookCount(q.count, "required input", 0)
	if masks, ok := reportRules(m.cfg, m.profileName, d.title); !ok {
		q.status = "Masks unknown"
	} else if len(masks) > 0 {
		q.summary = fmt.Sprintf("%d required · %s", q.count, quickLookCount(len(masks), "mask", 0))
	}
	params := msg.params
	q.field = func(i int) (string, string) { return params[i].Name, params[i].Type }
}

func (m *Model) closeQuickLook() {
	if m.dialog.cancel != nil {
		m.dialog.cancel()
	}
	m.dialog = nil
}

func (m *Model) syncQuickLook() {
	if !m.looking() {
		return
	}
	d := m.dialog
	q := d.look
	switch {
	case d.data != nil:
		g := m.columnGrid()
		if g == nil || g.Data != d.data || g.Projection() != q.projection {
			m.closeQuickLook()
			return
		}
		if len(d.data.Rows) == 0 {
			d.title, q.count, q.note = "Empty result", 0, "No rows loaded"
		} else {
			d.title = fmt.Sprintf("Row %d/%d", d.row+1, len(d.data.Rows))
			q.count, q.note = g.ColumnCount(), ""
		}
		switch {
		case g.Partial:
			q.status = "Partial"
		case g.Data.Truncated:
			q.status = "Truncated"
		default:
			q.status = "Loaded"
		}
	case q.picker != nil:
		if q.picker != m.picker {
			m.closeQuickLook()
		}
	default:
		sel, _ := m.sidebar.SelectedTable()
		if m.activePanel != panelSidebar || m.catalog != q.catalog || sel.Schema != d.schema || sel.Table != d.table {
			m.closeQuickLook()
		}
	}
}

func (m *Model) quickLookInput(key string, msg tea.Msg) tea.Cmd {
	d := m.dialog
	switch key {
	case "esc", "q", "space", "f2", "enter":
		m.closeQuickLook()
		return nil
	case "ctrl+x":
		if d.look.picker != nil {
			m.closeQuickLook()
		} else if m.cancelQuery != nil {
			return m.input(msg)
		}
		return nil
	case "up", "k":
		d.offset--
	case "down", "j":
		d.offset++
	case "pgup":
		d.offset -= m.quickLookRows()
	case "pgdown":
		d.offset += m.quickLookRows()
	case "home", "g":
		d.offset = 0
	case "end", "G":
		d.offset = d.look.count - 1
	}
	d.offset = max(0, min(d.offset, d.look.count-1))
	return nil
}
