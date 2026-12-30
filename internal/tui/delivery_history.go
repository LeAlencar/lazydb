package tui

import (
	"context"
	"crypto/rand"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/receipts"
)

type deliveryHistory struct {
	keep            int
	profile, client string
	event           string
	demo            bool
}

// KeepReceipts opts in only the launch target. Selecting another client or
// opening another profile with the same URL never inherits this permission.
func (m *Model) KeepReceipts(keep int) {
	m.deliveries = deliveryHistory{keep: keep, profile: m.profileName, client: m.clientName, demo: m.profileName == "" && m.dsn == db.DemoDSN}
}

// Capture the target and reviewed output positions on the event loop. Do
// the actual write in the owning tab's worker, after the files are closed.
func (m Model) deliveryHistory() deliveryHistory {
	h := m.deliveries
	if h.keep == 0 || m.profileName != h.profile || m.clientName != h.client || m.pinned(m.workspace) ||
		h.profile == "" && (!h.demo || m.dsn != db.DemoDSN) {
		return deliveryHistory{}
	}
	h.event = rand.Text()
	return h
}

const deliveryHistoryWarning = "Export succeeded. Private history could not be saved."

func (h deliveryHistory) save(ctx context.Context, d receipts.Delivery) string {
	d.Source, d.Profile, d.Demo = "tui", h.profile, h.demo
	if d.Save(ctx, h.keep, h.event) != nil {
		return deliveryHistoryWarning
	}
	return ""
}

func (h deliveryHistory) report(ctx context.Context, name string, o export.Options, s export.Summary) string {
	if h.keep == 0 || s.Metadata == nil {
		return ""
	}
	d := receipts.Delivery{Report: name, RowCount: s.RowCount, Metadata: *s.Metadata}
	if o.CSV != "" {
		d.Formats = append(d.Formats, "csv")
	}
	if o.HTML != "" {
		d.Formats = append(d.Formats, "html")
	}
	return h.save(ctx, d)
}

func (h deliveryHistory) grid(ctx context.Context, e *exportDraft, fields []export.Field, count int) string {
	if h.keep == 0 {
		return ""
	}
	m := export.Metadata{Scope: "loaded_result", Completeness: "complete", MaskedColumns: []int{}}
	switch {
	case e.page > 0 && e.full:
		m.Scope = "table_result"
	case e.page > 0:
		m.Scope = "table_page"
	case e.full:
		m.Scope = "query_result"
	}
	if e.partial && !e.full {
		m.Completeness, m.OutputTruncated = "incomplete", true
	}
	for i, f := range fields {
		if f.Mask {
			m.MaskedColumns = append(m.MaskedColumns, i)
		}
	}
	return h.save(ctx, receipts.Delivery{Formats: []string{e.format}, RowCount: count, Metadata: m})
}
