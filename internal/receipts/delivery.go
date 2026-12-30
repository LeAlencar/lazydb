package receipts

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/privatefile"
)

var ErrNoPaths = errors.New("this delivery summary has no retained paths")

// Delivery is the entire input to the path-free history writer. Never pass a
// raw result, SQL, a filename or a recovery record to the store.
type Delivery struct {
	Source, Profile, Report string
	Demo                    bool
	Formats                 []string
	RowCount                int
	Metadata                export.Metadata
}

// Save retains one summary per completed delivery. The producer supplies a
// stable identity for the event, independent of the counts. Use a keyed tag
// so even a ZIP digest or a generated file ID stays out of history.
func (d Delivery) Save(ctx context.Context, keep int, identity string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if keep < 1 || keep > MaxKeep || identity == "" || d.Demo != (d.Profile == "") || !d.Demo && !config.ValidPublicName(d.Profile) {
		return errStore
	}
	r := record{Formats: d.Formats, Details: Details{
		Time: time.Now().UTC(), Target: "saved", Source: d.Source, Profile: d.Profile, Report: d.Report,
		RowCount: d.RowCount, Metadata: d.Metadata, Truncated: d.Metadata.OutputTruncated, Verification: "unchecked",
	}}
	// Policy byte budgets are unnecessary for reconciling a delivery.
	r.Metadata.MaxBytes = 0
	if d.Demo {
		r.Target = "demo"
	}
	if d.Source == "cli" {
		r.Verification = "verified"
	}
	key, err := privatefile.Key("receipt-trend.key", true)
	if err != nil {
		return errStore
	}
	mac := hmac.New(sha256.New, key)
	if err := json.NewEncoder(mac).Encode([]string{"lazydb/receipts/event/v1", r.Source, r.Target, r.Profile, r.Report, r.Metadata.Scope, identity}); err != nil {
		return errStore
	}
	r.Event = hex.EncodeToString(mac.Sum(nil))
	return r.save(ctx, keep)
}

// Summary records are distinct from CLI reports with private references.
// Accept only closed sets of labels, including when reading the local store.
func (r record) validDelivery() bool {
	if len(r.Files) != 0 || r.Provenance != nil || len(r.Formats) == 0 || len(r.Formats) > 6 ||
		r.Target == "direct" || (r.Target == "saved") != (r.Profile != "") || len(r.Event) != 64 {
		return false
	}
	if _, err := hex.DecodeString(r.Event); err != nil {
		return false
	}
	scope := r.Metadata.Scope
	var allowed []string
	switch r.Source {
	case "cli":
		if scope != "query_result" || r.Report == "" || r.Verification != "verified" || r.Truncated || len(r.Formats) < 2 || r.Formats[0] != "zip" {
			return false
		}
		allowed = []string{"zip", "csv", "html", "pdf", "xlsx", "parquet"}
	case "tui":
		if r.Verification != "unchecked" {
			return false
		}
		if r.Report != "" {
			if scope != "query_result" {
				return false
			}
			allowed = []string{"csv", "html"}
		} else {
			if len(r.Formats) != 1 || !slices.Contains([]string{"table_page", "table_result", "loaded_result", "query_result"}, scope) {
				return false
			}
			allowed = []string{"csv", "html", "markdown", "json"}
		}
	case "mcp":
		if r.Target != "saved" || scope != "query_result" || r.Verification != "unchecked" {
			return false
		}
		allowed = []string{"csv", "html", "xlsx"}
	default:
		return false
	}
	for i, format := range r.Formats {
		if !slices.Contains(allowed, format) || slices.Contains(r.Formats[:i], format) {
			return false
		}
	}
	return true
}

func (r record) entry(id int64) Entry {
	e := Entry{ID: id, Details: r.Details}
	for _, format := range r.Formats {
		e.Files = append(e.Files, File{Format: format, Status: "not_recorded"})
	}
	return e
}

func (e Entry) HasPaths() bool {
	return len(e.Files) > 0 && e.Files[0].Status != "not_recorded"
}
