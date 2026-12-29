package tui

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/activity"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/receipts"
)

// The three shortcuts share a snapshot with Profiles. The profile cursor
// and the user's filter stay independent of the asynchronous lists.
type homeOverview struct {
	stars            map[string]bool
	drafts           []homeItem
	pending, reports homeList
	cancel           context.CancelFunc
}

type homeList struct {
	status, empty string
	items         []homeItem
}

type homeOverviewResult struct {
	owner            *homeOverview
	pending, reports homeList
}

// Local receipts and activity have different opt-ins from SQL history.
// Never infer the owner of an anonymous connection from its credentials.
// Offline Home has no selected client. A live tab sees only its exact scope.
func (m Model) loadHomeOverview() tea.Cmd {
	if m.home == nil || m.home.overview == nil {
		return nil
	}
	o := m.home.overview
	for _, b := range m.buffers {
		if b.review != "" {
			o.drafts = append(o.drafts, homeItem{action: "review", title: fmt.Sprintf("Draft %d", b.number),
				buffer: b.number, production: m.production, detail: "review"})
		}
	}
	includeActivity, kept := os.Getenv(activity.Environment) == "1", m.cfg.HomeReceipts
	disabled := homeList{status: "off", empty: "Activity is off"}
	o.pending = disabled
	o.reports = homeList{status: "off", empty: "Report summaries are off"}
	if !includeActivity && !kept {
		return nil
	}
	target, profile, fingerprint := "", m.profileName, ""
	switch {
	case !m.hasTarget():
	case profile != "" && !m.pinned(m.workspace) && m.availableHomeProfile():
		target, fingerprint = "saved", activity.Profile(profile)
	case profile == "" && m.dsn == db.DemoDSN:
		target, fingerprint = "demo", "demo"
	default:
		if includeActivity {
			o.pending = homeList{status: "unavailable", empty: "No unique profile scope"}
		}
		o.reports = homeList{status: "unavailable", empty: "No unique profile scope"}
		return nil
	}
	loading := homeList{status: "loading", empty: "Reading local summaries…"}
	if includeActivity {
		o.pending = loading
	}
	o.reports = loading
	ctx, cancel := context.WithCancel(m.session)
	o.cancel = cancel
	return request(ctx, 4*time.Second, func(ctx context.Context) tea.Msg {
		result := homeOverviewResult{owner: o, pending: disabled}
		var calls activity.Overview
		var saved []receipts.Outcome
		var activityErr, historyErr error
		if includeActivity {
			calls, activityErr = activity.ReadOverview(ctx, fingerprint)
			result.pending = homePending(calls, activityErr)
		}
		if kept {
			saved, historyErr = receipts.Recent(ctx, target, profile)
		}
		result.reports = homeOutcomes(calls.Reports, saved, activityErr != nil || historyErr != nil)
		return result
	})
}

func (m Model) availableHomeProfile() bool {
	i, err := m.cfg.Find(m.profileName)
	return err == nil && m.cfg.Connections[i].Validate() == nil
}

func (o *homeOverview) pendingStatus() string {
	if len(o.drafts) == 0 {
		return o.pending.status
	}
	switch o.pending.status {
	case "off", "unavailable", "loading":
		return fmt.Sprintf("%d · MCP %s", len(o.drafts), o.pending.status)
	}
	n := strconv.Itoa(len(o.drafts) + len(o.pending.items))
	if strings.HasSuffix(o.pending.status, "+") {
		n += "+"
	}
	return n
}

func homePending(calls activity.Overview, err error) homeList {
	if err != nil {
		return homeList{status: "unavailable", empty: "Activity unavailable"}
	}
	list := homeList{status: strconv.Itoa(len(calls.Reviews)), empty: "No pending reviews"}
	if calls.MoreReviews {
		list.status += "+"
	}
	for _, n := range calls.Reviews {
		list.items = append(list.items, homeItem{action: "notice", title: "MCP " + n.ShortID, detail: n.Time.Local().Format("15:04:05"),
			notice: &dialog{title: "Pending review", lines: []string{
				"Call " + n.ShortID, "lazydb activity → 4", "Decide in the existing private inbox.",
			}}})
	}
	return list
}

func homeOutcomes(calls []activity.Notice, saved []receipts.Outcome, failed bool) homeList {
	type outcome struct {
		ended time.Time
		item  homeItem
	}
	var outcomes []outcome
	add := func(when time.Time, label, status, hint string) {
		date := when.Local().Format("Jan 02 15:04")
		item := homeItem{action: "notice", title: when.Local().Format("15:04") + "  " + label, detail: status,
			notice: &dialog{title: "Report outcome", lines: []string{label, date + " · " + status, hint}}}
		outcomes = append(outcomes, outcome{when, item})
	}
	for _, n := range calls {
		add(n.Time, "MCP "+n.ShortID, n.Status, "lazydb activity → 3")
	}
	for _, r := range saved {
		label := fmt.Sprintf("Receipt #%d", r.ID)
		if r.Report != "" {
			label = r.Report + " · " + label
		}
		if r.Profile != "" {
			label = r.Profile + " / " + label
		}
		status := "complete"
		if r.Truncated {
			status = "truncated"
		}
		add(r.Time, label, status, "lazydb receipts list")
	}
	slices.SortStableFunc(outcomes, func(a, b outcome) int { return b.ended.Compare(a.ended) })
	list := homeList{status: "none", empty: "No recent reports"}
	for _, r := range outcomes[:min(len(outcomes), receipts.DefaultLimit)] {
		list.items = append(list.items, r.item)
	}
	if len(list.items) > 0 {
		list.status = list.items[0].detail
		if failed {
			list.status += "*"
		}
	} else if failed {
		list.status, list.empty = "unavailable", "Report summaries unavailable"
	}
	return list
}

func (m Model) finishHomeOverview(result homeOverviewResult) {
	h := m.home
	if h == nil || h.overview != result.owner || result.owner.cancel == nil {
		return
	}
	o := h.overview
	o.cancel()
	o.cancel = nil
	o.pending, o.reports = result.pending, result.reports
	if h.shortcut == "p" || h.shortcut == "r" {
		h.overviewItems()
	}
}

func (m *Model) homeShortcut(key string) {
	h := m.home
	if h.overview == nil {
		return
	}
	if h.parent != nil {
		m.home = h.parent
		if h.shortcut == key {
			return
		}
	}
	base := m.home
	m.home = &homeScreen{sections: base.sections, parent: base, overview: base.overview, shortcut: key}
	m.home.overviewItems()
}

func (h *homeScreen) overviewItems() {
	o := h.overview
	row := h.row
	switch h.shortcut {
	case "f":
		h.empty = "Ctrl+S stars a client"
		h.items = nil
		for _, e := range h.parent.items {
			if o.stars[e.client] {
				h.items = append(h.items, e)
			}
		}
	case "p":
		h.empty, h.items = o.pending.empty, slices.Concat(o.drafts, o.pending.items)
	case "r":
		h.empty, h.items = o.reports.empty, o.reports.items
	}
	h.search(h.filter)
	h.row = max(0, min(row, len(h.matches)-1))
}

func (m *Model) starHomeClient() {
	h := m.home
	if h.overview == nil || len(h.matches) == 0 {
		return
	}
	e := h.matches[h.row]
	if e.client == "" {
		h.note = "Select a client profile"
		return
	}
	change := clientChange{action: starClient, from: e.client}
	if err := change.save(m.cfg); err != nil {
		h.note = err.Error()
		return
	}
	stars := h.overview.stars
	if stars[e.client] {
		delete(stars, e.client)
	} else {
		stars[e.client] = true
	}
	h.note = ""
	if h.shortcut == "f" {
		h.overviewItems()
	}
}
