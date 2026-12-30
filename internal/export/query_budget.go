package export

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/lealencar/lazydb/internal/db"
)

// QueryJSON is the positional result shared by the CLI and MCP. Keep the
// original fields in the same order as the CLI's sorted JSON object keys.
type QueryJSON struct {
	Columns       []string    `json:"columns"`
	NextPageToken string      `json:"next_page_token,omitempty"`
	RowCount      int         `json:"row_count"`
	Rows          [][]*string `json:"rows"`
	Truncated     bool        `json:"truncated"`
	Budget        int         `json:"budget,omitempty" jsonschema:"Effective estimated token ceiling after any byte cap."`
	Estimated     int         `json:"estimated_tokens,omitempty" jsonschema:"One estimated token per serialized UTF-8 byte."`
	LimitedBy     string      `json:"limited_by,omitempty" jsonschema:"With a budget: none, rows, budget or bytes. Zero returned rows with truncated true means the first row did not fit."`
}

var ErrQueryBudget = errors.New("query budget too small for column names and result metadata, select fewer columns or increase the budget")

type QueryBudget struct {
	Tokens   int
	MaxBytes int  // Optional hard ceiling on the encoded result.
	Newline  bool // The CLI appends one line feed. MCP measures structured content alone.
}

// Fit returns the longest prefix of whole rows within the tighter bound.
// Only the two possible envelopes and each candidate row are serialized.
func (b QueryBudget) Fit(ctx context.Context, src *db.QueryResult) (QueryJSON, error) {
	if err := ctx.Err(); err != nil {
		return QueryJSON{}, err
	}
	limit, reason := b.Tokens, "budget"
	if b.MaxBytes > 0 && b.MaxBytes <= limit {
		limit, reason = b.MaxBytes, "bytes"
	}
	// Avoid encoding a single label or cell already larger than the budget.
	left := limit
	for _, label := range src.Columns {
		left -= len(label)
		if left < 0 {
			return QueryJSON{}, ErrQueryBudget
		}
	}
	partial := QueryJSON{
		Columns: src.Columns, Rows: [][]*string{}, Budget: limit, Estimated: 1,
		Truncated: true, LimitedBy: reason,
	}
	final := partial
	final.Truncated, final.LimitedBy = src.Truncated, "none"
	if src.Truncated {
		final.LimitedBy = "rows"
	}
	// The last row can change both truncated and limited_by. Measure the
	// final shape separately so reserving the longer marker never costs a row.
	partialSize, finalSize := b.envelopeSize(partial), b.envelopeSize(final)
	prefix := func(count, payload int) QueryJSON {
		candidate, base := partial, partialSize
		if count == len(src.Rows) {
			candidate, base = final, finalSize
		}
		candidate.RowCount = count
		candidate.Estimated = querySize(base, payload, count)
		return candidate
	}
	result := prefix(0, 0)
	if result.Estimated > limit {
		return QueryJSON{}, ErrQueryBudget
	}
	payload := 0
rows:
	for i := range src.Rows {
		if err := ctx.Err(); err != nil {
			return QueryJSON{}, err
		}
		row := jsonRow(src, i)
		for _, cell := range row {
			if cell != nil {
				left -= len(*cell)
				if left < 0 {
					break rows
				}
			}
		}
		data, _ := json.Marshal(row)
		if i > 0 {
			payload++ // comma between rows
		}
		payload += len(data)
		candidate := prefix(i+1, payload)
		if candidate.Estimated > limit {
			break
		}
		candidate.Rows = append(result.Rows, row)
		result = candidate
	}
	return result, ctx.Err()
}

func (b QueryBudget) envelopeSize(empty QueryJSON) int {
	data, _ := json.Marshal(empty) // Only strings, integers, booleans and slices.
	if b.Newline {
		return len(data) + 1
	}
	return len(data)
}

// Replace the single-digit row_count and estimated_tokens placeholders.
// Increasing the estimate can itself cross another power of ten.
func querySize(base, payload, rows int) int {
	n := base + payload + len(strconv.Itoa(rows)) - 1
	for digits := 1; digits < len(strconv.Itoa(n)); digits++ {
		n++
	}
	return n
}
