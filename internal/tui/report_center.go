package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/receipts"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/tui/components/reportcenter"
)

type reportCenter struct {
	reportcenter.Model
	target reportTarget
}

type reportCenterResult struct {
	picker *switcher
	data   reportcenter.Snapshot
}

func (m Model) centerCurrent() bool {
	if m.pinned(m.workspace) || m.picker.center.target != m.reportTarget() {
		return false
	}
	if m.profileName != "" {
		_, err := m.cfg.Find(m.profileName)
		return err == nil
	}
	return true
}

func (m *Model) openReportCenter() tea.Cmd {
	m.picker = &switcher{title: "Report Center", center: &reportCenter{target: m.reportTarget()}}
	if !m.centerCurrent() {
		m.closePicker()
		m.notify("Report Center", "Profile changed. Reopen the profile to browse reports.")
		return nil
	}
	return m.refreshReportCenter()
}

func (m *Model) closeReportCenter() {
	if d := m.dialog; d != nil && d.mode == reportCenterDialog {
		if d.cancel != nil {
			d.cancel()
		}
		m.dialog = nil
	}
	m.closePicker()
}

func (m *Model) refreshReportCenter() tea.Cmd {
	p := m.picker
	if p.cancel != nil {
		p.cancel()
	}
	scope := reportcenter.NewScope(m.profileName, m.clientName, m.dsn == db.DemoDSN, m.cfg.Clients)
	owner, cancel := context.WithCancel(m.session)
	p.cancel, p.loading = cancel, true
	m.beginWork(searchWork)
	return request(owner, 5*time.Second, func(ctx context.Context) tea.Msg {
		return reportCenterResult{p, scope.Load(ctx)}
	})
}

func (m *Model) finishReportCenter(msg reportCenterResult) {
	p := m.picker
	if p == nil || p != msg.picker || !m.centerCurrent() {
		return
	}
	p.cancel()
	p.loading = false
	m.finishWork(searchWork, false)
	p.center.SetData(msg.data)
}

func (m Model) centerIdentity(width int) string {
	guard := ""
	if m.production {
		guard = "PROD  "
	}
	if m.clientName != "" && width > 0 {
		return guard + m.clientIdentity(width-len(guard))
	}
	if m.profileName == "" && m.dsn != db.DemoDSN {
		return guard + "Direct connection"
	}
	return render.Cell(m.searchLabel())
}

func (m Model) centerMasks() int {
	if i := m.picker.center.Selected(); i != nil && i.CanReview {
		required, _ := reportRules(m.cfg, m.profileName, i.Report)
		return len(required)
	}
	return 0
}

func (m Model) reportCenterView() string {
	view := m.picker.center.View(m.width, m.height, m.centerIdentity(m.width-4), m.centerMasks(), m.picker.loading)
	if m.dialog != nil {
		return m.dialogView(view)
	}
	return view
}

func (m *Model) reportCenterInput(msg tea.Msg) tea.Cmd {
	if !m.centerCurrent() {
		return nil
	}
	p := m.picker
	action := p.center.Update(msg, m.height)
	switch action {
	case reportcenter.Close:
		m.closeReportCenter()
	case reportcenter.Refresh:
		return m.refreshReportCenter()
	}
	if p.loading || m.width < 32 || m.height < 12 {
		return nil
	}
	i := p.center.Selected()
	switch action {
	case reportcenter.Review:
		if m.pool == nil {
			client, name := m.clientName, i.Report
			return m.loadCenterDialog("Saved report · offline", func(context.Context) []string {
				if description := describeReport(client, name); description != nil {
					return description.lines
				}
				return []string{"Template unavailable. Refresh with Ctrl+R."}
			})
		}
		// Keep the center underneath the ordinary guarded form. Esc restores
		// its exact filter, section and selection without another disk read.
		return m.openReport(i.Report)
	case reportcenter.Details:
		lines := append([]string{m.centerIdentity(0)}, i.Details(m.centerMasks())...)
		m.dialog = &dialog{mode: reportCenterDialog, title: "Report details", lines: lines}
	case reportcenter.Paths:
		return m.revealReportPaths(*i.Receipt)
	}
	return nil
}

func (m *Model) revealReportPaths(e receipts.Entry) tea.Cmd {
	title := fmt.Sprintf("Receipt #%d paths", e.ID)
	return m.loadCenterDialog(title, func(ctx context.Context) []string {
		paths, err := e.Reveal(ctx)
		if err != nil || ctx.Err() != nil {
			return []string{"Receipt unavailable. Refresh with Ctrl+R."}
		}
		var lines []string
		for _, f := range paths.Files {
			lines = append(lines, strings.ToUpper(f.Format)+" · "+f.Status, render.Cell(f.Path))
		}
		return lines
	})
}

func (m *Model) loadCenterDialog(title string, load func(context.Context) []string) tea.Cmd {
	owner, cancel := context.WithCancel(m.session)
	d := &dialog{mode: reportCenterDialog, title: title, lines: []string{"Loading…"}, cancel: cancel}
	m.dialog = d
	return request(owner, 5*time.Second, func(ctx context.Context) tea.Msg {
		if ctx.Err() != nil {
			return nil
		}
		return dialogResult{owner: d, lines: load(ctx)}
	})
}
