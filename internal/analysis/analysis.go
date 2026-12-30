// Package analysis keeps only explicitly saved, masked positional results.
// It never resolves database targets or opens a profile.
package analysis

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/rowdata"
)

const (
	DefaultTTL = 15 * time.Minute
	MaxTTL     = time.Hour
	MaxResults = 16
	MaxBytes   = 4 << 20
)

var (
	idPattern  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	errID      = errcode.InvalidInput.New("expected one analysis ID from analysis save")
	errMissing = errors.New("saved analysis not found")
	errExpired = errors.New("saved analysis expired")
	errStore   = errors.New("cannot access private analysis store")
	errRecord  = errors.New("saved analysis is unreadable or damaged")
)

// Metadata excludes labels as well as cells. Mask indexes are zero-based.
type Metadata struct {
	ID            string    `json:"id"`
	CapturedAt    time.Time `json:"captured_at"`
	ExpiresAt     time.Time `json:"expires_at"`
	RowCount      int       `json:"row_count"`
	ColumnCount   int       `json:"column_count"`
	MaskedColumns []int     `json:"masked_columns"`
	Truncated     bool      `json:"truncated"`
	Completeness  string    `json:"completeness"`
}

type record struct {
	CapturedAt    time.Time
	ExpiresAt     time.Time
	MaskedColumns []int
	Rows          json.RawMessage
}

func (r record) metadata(id string, rows *db.QueryResult) Metadata {
	m := Metadata{
		ID: id, CapturedAt: r.CapturedAt, ExpiresAt: r.ExpiresAt,
		RowCount: len(rows.Rows), ColumnCount: len(rows.Columns), MaskedColumns: r.MaskedColumns,
		Truncated: rows.Truncated, Completeness: "complete",
	}
	if m.Truncated {
		m.Completeness = "incomplete"
	}
	return m
}

// Save bounds and masks the complete input before touching private storage.
// Re-encode only the positional contract, never the original document.
func Save(ctx context.Context, in io.Reader, mask export.Mask, ttl time.Duration) (Metadata, error) {
	if ttl < time.Second || ttl > MaxTTL {
		return Metadata{}, errcode.InvalidInput.New("analysis save requires --ttl between 1s and 1h")
	}
	input, err := rowdata.ReadPositional(ctx, in)
	if err != nil {
		if ctx.Err() != nil {
			return Metadata{}, ctx.Err()
		}
		return Metadata{}, errcode.InvalidInput.Wrap(err)
	}
	rows, err := mask.Apply(input)
	if err != nil {
		return Metadata{}, err
	}
	review, err := mask.Review(rows.Columns)
	if err != nil {
		return Metadata{}, err
	}
	var buf bytes.Buffer
	if export.WriteJSON(&buf, rows) != nil || buf.Len() > MaxBytes {
		return Metadata{}, errcode.InvalidInput.New("masked analysis exceeds the 4 MiB result limit")
	}
	if err := ctx.Err(); err != nil {
		return Metadata{}, err
	}
	var token [16]byte
	rand.Read(token[:])
	id := hex.EncodeToString(token[:])
	now := time.Now().UTC()
	r := record{now, now.Add(ttl), review.MaskedColumns, buf.Bytes()}
	if err := publish(ctx, id, r); err != nil {
		return Metadata{}, err
	}
	return r.metadata(id, rows), nil
}

// Read returns exactly one authenticated result to a local caller, without
// extending its lifetime. Even a metadata check verifies the full record.
func Read(ctx context.Context, id string) (Metadata, *db.QueryResult, error) {
	if !idPattern.MatchString(id) {
		return Metadata{}, nil, errID
	}
	r, err := load(ctx, id)
	if err != nil {
		return Metadata{}, nil, err
	}
	input, err := rowdata.ReadInput(ctx, bytes.NewReader(r.Rows), "json")
	if ctx.Err() != nil {
		return Metadata{}, nil, ctx.Err()
	}
	if err != nil || !input.TruncationKnown || r.MaskedColumns == nil {
		return Metadata{}, nil, errRecord
	}
	for i, col := range r.MaskedColumns {
		if col < 0 || col >= len(input.Columns) || i > 0 && col <= r.MaskedColumns[i-1] {
			return Metadata{}, nil, errRecord
		}
	}
	if !time.Now().Before(r.ExpiresAt) {
		return Metadata{}, nil, errExpired
	}
	return r.metadata(id, &input.QueryResult), &input.QueryResult, nil
}
