package schedule

import (
	"context"

	"github.com/lealencar/lazydb/internal/config"
)

// Overview is the public part of one saved schedule. Browsing never prepares
// a plan, so even a removed template or preset still has an outcome.
type Overview struct {
	Name, Status                string
	Report, Preset, Daily, Zone string
	Latest                      *Receipt
}

func ForProfile(ctx context.Context, profile string) ([]Overview, error) {
	if profile == "" {
		return nil, nil
	}
	var list []Overview
	err := visit(ctx, func(s *state) error {
		d := s.Definition
		if d.Profile != profile {
			return nil
		}
		if _, err := d.clock(); err != nil || (d.Report == "") == (d.Preset == "") ||
			d.Report != "" && !config.ValidReportName(d.Report) ||
			d.Preset != "" && !config.ValidReportName(d.Preset) {
			return errStore
		}
		item := Overview{Name: s.Name, Status: s.status().Status, Report: d.Report, Preset: d.Preset, Daily: d.Daily, Zone: d.Zone}
		if len(s.Receipts) > 0 {
			last := s.Receipts[0]
			switch last.Status {
			case "success":
				if last.RowCount == nil || last.Metadata == nil ||
					last.Metadata.Completeness != "complete" && last.Metadata.Completeness != "incomplete" {
					return errStore
				}
			case "claimed", "invalid_plan", "profile_failed", "connection_failed", "destination_failed",
				"conflict", "export_failed", "timeout", "canceled":
			default:
				return errStore
			}
			if last.Name != s.Name || last.StartedAt == nil {
				return errStore
			}
			item.Latest = &last
		}
		list = append(list, item)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return list, nil
}
