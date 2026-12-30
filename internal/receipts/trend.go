package receipts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"math"
	"slices"
	"time"

	"github.com/lealencar/lazydb/internal/config"
)

const (
	MinWindow          = 3
	DefaultWindow      = 5
	MaxWindow          = 30
	DefaultWarnPercent = 25
)

// Provenance contains only private keyed tags, never the values that produced
// them. Older records and runs without an explicit delivery ID have no tags.
type Provenance struct {
	Owner    []byte `json:"owner"`
	Scope    []byte `json:"scope"`
	Delivery []byte `json:"delivery"`
}

func (p *Provenance) known() bool {
	return p != nil && len(p.Owner) == sha256.Size && len(p.Scope) == sha256.Size && len(p.Delivery) == sha256.Size
}

type TrendOptions struct {
	Window      int `json:"window"`
	WarnRows    int `json:"warn_rows"`
	WarnPercent int `json:"warn_percent"`
}

func (o TrendOptions) Valid() bool {
	return o.Window >= MinWindow && o.Window <= MaxWindow && o.WarnRows >= 0 && o.WarnPercent >= 0
}

type Trend struct {
	Profile string `json:"profile"`
	Report  string `json:"report"`
	TrendOptions
	Status   string     `json:"status"`
	Current  *Run       `json:"current,omitempty"`
	Baseline []Run      `json:"baseline"`
	Previous *Change    `json:"previous,omitempty"`
	Median   *Change    `json:"median,omitempty"`
	Excluded Exclusions `json:"excluded"`
	Warning  bool       `json:"warning"`
}

type Run struct {
	ID       int64     `json:"id"`
	Time     time.Time `json:"time"`
	RowCount int       `json:"row_count"`
}

type Change struct {
	ReferenceRows float64  `json:"reference_rows"`
	DeltaRows     float64  `json:"delta_rows"`
	DeltaPercent  *float64 `json:"delta_percent,omitempty"`
	Warning       bool     `json:"warning"`
}

type Exclusions struct {
	UnknownScope   int `json:"unknown_scope"`
	DifferentScope int `json:"different_scope"`
	Incomplete     int `json:"incomplete"`
	Retries        int `json:"retries"`
}

// Compare anchors on the latest receipt for the exact saved profile and
// template. Never silently replace an unusable current delivery with an
// older one. No file status or path enters the result.
func Compare(ctx context.Context, profile, report string, owner []byte, opts TrendOptions) (Trend, error) {
	if !opts.Valid() || !config.ValidPublicName(profile) || !config.ValidReportName(report) {
		return Trend{}, errStore
	}
	t := Trend{Profile: profile, Report: report, TrendOptions: opts, Status: "no_history", Baseline: []Run{}}
	if err := t.collect(ctx, owner, nil); err != nil {
		return Trend{}, err
	}
	if n := len(t.Baseline); n > 0 {
		prev := t.Baseline[0].RowCount
		t.Previous = opts.change(t.Current.RowCount, prev, prev)
		t.Warning = t.Previous.Warning
		if n >= MinWindow {
			counts := make([]int, n)
			for i, r := range t.Baseline {
				counts[i] = r.RowCount
			}
			slices.Sort(counts)
			t.Median = opts.change(t.Current.RowCount, counts[(n-1)/2], counts[n/2])
			t.Warning = t.Warning || t.Median.Warning
			t.Status = "compared"
		}
	}
	return t, nil
}

// Previous uses the same selection as trend with an in-flight delivery
// as the anchor. A retry cannot provide its own baseline.
func Previous(ctx context.Context, profile, report string, current *Provenance) (int, bool, error) {
	if !current.known() {
		return 0, false, nil
	}
	t := Trend{Profile: profile, Report: report, TrendOptions: TrendOptions{Window: 1}}
	if err := t.collect(ctx, current.Owner, current); err != nil || len(t.Baseline) == 0 {
		return 0, false, err
	}
	return t.Baseline[0].RowCount, true, nil
}

func (t *Trend) collect(ctx context.Context, owner []byte, current *Provenance) error {
	var scope []byte
	seen := make(map[string]bool)
	if current != nil {
		scope = current.Scope
		seen[string(current.Delivery)] = true
	}
	return scan(ctx, 0, func(id int64, r record) bool {
		if r.Target != "saved" || r.Profile != t.Profile || r.Report != t.Report {
			return true
		}
		// Exclude summary-only producers from both trends and quality baselines.
		if len(r.Formats) > 0 {
			return true
		}
		p := r.Provenance
		if !p.known() || !bytes.Equal(p.Owner, owner) {
			if scope == nil {
				t.Status = "unknown_scope"
				return false
			}
			t.Excluded.UnknownScope++
			return true
		}
		// The last recorded attempt supersedes earlier attempts even when
		// it was incomplete or used different filters.
		if seen[string(p.Delivery)] {
			t.Excluded.Retries++
			return true
		}
		seen[string(p.Delivery)] = true
		run := Run{ID: id, Time: r.Time, RowCount: r.RowCount}
		if scope == nil {
			t.Current = &run
			if r.Metadata.Completeness != "complete" {
				t.Status = "incomplete"
				return false
			}
			scope = p.Scope
			t.Status = "insufficient_history"
			return true
		}
		switch {
		case r.Metadata.Completeness != "complete":
			t.Excluded.Incomplete++
		case !bytes.Equal(p.Scope, scope):
			t.Excluded.DifferentScope++
		default:
			t.Baseline = append(t.Baseline, run)
		}
		return len(t.Baseline) < t.Window
	})
}

// Average the two middle counts for even samples. Subtract before conversion
// to preserve a one-row change even near the largest representable count.
func (o TrendOptions) change(current, low, high int) *Change {
	ref := (float64(low) + float64(high)) / 2
	delta := (float64(current-low) + float64(current-high)) / 2
	c := &Change{ReferenceRows: ref, DeltaRows: delta, Warning: o.WarnRows > 0 && math.Abs(delta) >= float64(o.WarnRows)}
	if ref > 0 {
		c.DeltaPercent = new(delta * 100 / ref)
		c.Warning = c.Warning || o.WarnPercent > 0 && math.Abs(*c.DeltaPercent) >= float64(o.WarnPercent)
	}
	return c
}
