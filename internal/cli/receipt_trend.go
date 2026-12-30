package cli

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/privatefile"
	"github.com/lealencar/lazydb/internal/receipts"
	"github.com/lealencar/lazydb/internal/render"
)

const receiptKey = "receipt-trend.key"

// Key each tag separately so a copy of the history alone cannot be used to
// guess low-entropy filters or delivery IDs. Never persist a target digest.
func receiptTag(key []byte, kind string, fields ...any) []byte {
	if len(key) == 0 {
		return nil
	}
	mac := hmac.New(sha256.New, key)
	enc := json.NewEncoder(mac)
	if enc.Encode("lazydb/receipts/v1/"+kind) != nil || enc.Encode(fields) != nil {
		return nil
	}
	return mac.Sum(nil)
}

func receiptOwner(key []byte, cfg *config.Config, profile string) []byte {
	return receiptTag(key, "owner", profile, cfg.ClientForProfile(profile))
}

// Bind the exact template and arguments, including preset defaults. Defer
// key creation until the opted-in export and its stdout receipt both succeed.
func (o *options) bindReceiptSource(t *boundReport, cfg *config.Config, pool db.Backend) {
	o.receipts.report = t.Name
	if o.receipts.deliveryID != "" {
		o.receipts.provenance = func(m *export.Metadata) *receipts.Provenance {
			return o.receiptProvenance(t, cfg, pool, m, true)
		}
	}
}

func (o options) receiptProvenance(t *boundReport, cfg *config.Config, pool db.Backend, m *export.Metadata, createKey bool) *receipts.Provenance {
	target, err := db.TargetFingerprint(pool, "lazydb/receipts/v1", o.targetScope(cfg.ActiveConnection().SSH)...)
	if err != nil {
		return nil
	}
	key, err := privatefile.Key(receiptKey, createKey)
	if err != nil {
		return nil
	}
	owner := receiptOwner(key, cfg, o.name)
	masks := o.mask.Labels()
	for i, label := range masks {
		masks[i] = strings.ToLower(label)
	}
	slices.Sort(masks)
	masks = slices.Compact(masks)
	args := t.args
	if t.afterArgs != nil {
		args = t.afterArgs
	}
	scope := receiptTag(key, "scope", owner, t.Name, target, t.SourceHash(), args, masks, o.suggestions.accept, m.MaskedColumns, m.Limit)
	delivery := receiptTag(key, "delivery", owner, t.Name, o.receipts.deliveryID)
	if owner == nil || scope == nil || delivery == nil {
		return nil
	}
	return &receipts.Provenance{Owner: owner, Scope: scope, Delivery: delivery}
}

func printReceiptTrend(out io.Writer, t receipts.Trend) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s · profile %s\n", t.Report, render.Cell(t.Profile))
	if r := t.Current; r != nil {
		fmt.Fprintf(&b, "Latest #%d  %s  %s\n", r.ID, r.Time.Format(time.RFC3339), db.RowCountLabel(r.RowCount))
	}
	switch t.Status {
	case "no_history":
		b.WriteString("No retained receipts for this report and profile.\n")
	case "unknown_scope":
		b.WriteString("Latest receipt has unknown scope. Check the client and private key. Record deliveries with --delivery-id and --keep-receipts.\n")
	case "incomplete":
		b.WriteString("Latest export is incomplete. No comparison.\n")
	default:
		fmt.Fprintf(&b, "Prior deliveries %d/%d · warn at %d rows or %d%% (0 disables)\n", len(t.Baseline), t.Window, t.WarnRows, t.WarnPercent)
		if t.Previous != nil {
			printTrendChange(&b, fmt.Sprintf("Previous #%d", t.Baseline[0].ID), t.Previous)
		}
		if t.Median != nil {
			printTrendChange(&b, "Rolling median", t.Median)
		} else {
			fmt.Fprintf(&b, "Insufficient history for a median. Need %d comparable prior deliveries.\n", receipts.MinWindow)
		}
		if e := t.Excluded; e != (receipts.Exclusions{}) {
			fmt.Fprintf(&b, "Skipped %d unknown scope, %d different scope, %d incomplete, %d retries\n", e.UnknownScope, e.DifferentScope, e.Incomplete, e.Retries)
		}
	}
	_, err := io.WriteString(out, b.String())
	return err
}

func printTrendChange(b *strings.Builder, label string, c *receipts.Change) {
	percent := "percentage unavailable from zero"
	if c.DeltaPercent != nil {
		percent = fmt.Sprintf("%+.2f%%", *c.DeltaPercent)
	}
	fmt.Fprintf(b, "%s  %g rows  change %+g (%s)", label, c.ReferenceRows, c.DeltaRows, percent)
	if c.Warning {
		b.WriteString("  WARNING")
	}
	b.WriteByte('\n')
}
