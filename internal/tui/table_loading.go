package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/db"
)

const tableLoadingDelay = 150 * time.Millisecond

// This is a display event, not a database result. A background tab should
// receive its own delay without being marked unread.
type slowTableMsg struct {
	owner   context.Context
	columns []db.ColumnInfo
}

// The page worker stops the timer as soon as it returns, even if the UI
// hasn't received its result yet. Neither command waits for the other.
func tableDelayCmd(owner context.Context, columns <-chan []db.ColumnInfo) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-owner.Done():
			return nil
		case <-time.After(tableLoadingDelay):
		}
		msg := slowTableMsg{owner: owner}
		select {
		case msg.columns = <-columns:
		default:
		}
		return msg
	}
}

func (m *Model) finishPage() {
	// Only the original post-commit refresh may confirm a cell.
	m.pendingEdit = nil
	if m.recordMove != nil {
		m.recordMove.stop()
		m.recordMove = nil
	}
	if m.cancelPage != nil {
		m.cancelPage()
		m.cancelPage = nil
	}
}

func (m *Model) cancelTable() {
	m.finishPage()
	m.cancelSelection()
	m.selection, m.cancelSelection = nil, nil
	m.jump = objectFocus{}
	m.tableview.CancelLoading()
	m.statusbar.SetStatus("table load cancelled")
	m.layout()
}
