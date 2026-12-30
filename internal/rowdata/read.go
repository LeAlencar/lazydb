// Package rowdata reads bounded, offline results supplied by other programs.
// It never resolves a database target or interprets cell text as SQL.
package rowdata

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
)

const (
	MaxBytes      = 16 << 20
	MaxRows       = 100_000
	MaxColumns    = 256
	MaxCells      = 500_000
	MaxLabelBytes = 256
)

type reader struct {
	ctx            context.Context
	positionalOnly bool
	result         Input
	cells          int
	rowOffset      int
	positions      map[string]int
}

// Read validates the complete input before returning any rows.
func Read(ctx context.Context, input io.Reader, format string) (*db.QueryResult, error) {
	data, err := ReadInput(ctx, input, format)
	if err != nil {
		return nil, err
	}
	return &data.QueryResult, nil
}

// Input distinguishes a producer's explicit truncated=false from an omitted
// flag. A matching row_count alone says nothing about upstream truncation.
type Input struct {
	db.QueryResult
	TruncationKnown bool
}

func ReadInput(ctx context.Context, input io.Reader, format string) (*Input, error) {
	return readInput(ctx, input, format, false)
}

// ReadPositional selects only the positional fields of a trusted envelope.
// Ignore producer-specific metadata and require a definite truncation flag
// so that serializing the result cannot promote unknown to complete.
func ReadPositional(ctx context.Context, input io.Reader) (*db.QueryResult, error) {
	data, err := readInput(ctx, input, "json", true)
	if err != nil {
		return nil, err
	}
	if !data.TruncationKnown {
		return nil, errors.New("expected an explicit boolean truncated field")
	}
	return &data.QueryResult, nil
}

func readInput(ctx context.Context, input io.Reader, format string, positionalOnly bool) (*Input, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(input, MaxBytes+1))
	if err != nil {
		return nil, errors.New("cannot read row data")
	}
	if len(raw) > MaxBytes {
		return nil, fmt.Errorf("row data exceeds %d bytes", MaxBytes)
	}
	if !utf8.Valid(raw) {
		return nil, errors.New("row data must be UTF-8")
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	r := reader{ctx: ctx, positionalOnly: positionalOnly}
	switch format {
	case "csv":
		err = r.csv(raw)
	case "json", "jsonl":
		err = r.json(raw, format == "jsonl")
	default:
		return nil, errors.New("expected --input json, jsonl or csv")
	}
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(r.result.Columns) == 0 {
		return nil, errors.New("no columns found, supply a header or a columns and rows object")
	}
	if len(r.result.Rows) > 0 && len(r.result.Rows[0]) != len(r.result.Columns) {
		return nil, errors.New("row width does not match columns")
	}
	return &r.result, nil
}

func (r *reader) addRow(row []string, nulls []bool) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	n := len(r.result.Rows)
	if len(row) == 0 || len(row) > MaxColumns {
		return fmt.Errorf("expected 1 to %d columns", MaxColumns)
	}
	if n >= MaxRows || r.cells+len(row) > MaxCells {
		return fmt.Errorf("input exceeds %d rows or %d cells", MaxRows, MaxCells)
	}
	if n > 0 && len(row) != len(r.result.Rows[0]) {
		return fmt.Errorf("inconsistent column count at row %d", n+1)
	}
	r.cells += len(row)
	r.result.Rows = append(r.result.Rows, row)
	if nulls != nil {
		r.result.Nulls = append(r.result.Nulls, nulls)
	}
	return nil
}

func (r *reader) column(s string) error {
	if len(r.result.Columns) >= MaxColumns || len(s) > MaxLabelBytes {
		return fmt.Errorf("expected at most %d columns with labels up to %d bytes", MaxColumns, MaxLabelBytes)
	}
	r.result.Columns = append(r.result.Columns, s)
	return nil
}

func (r *reader) csv(raw []byte) error {
	// encoding/csv allocates the entire record before checking its width.
	// Bound the number of separators first, including in a malformed header.
	quoted, fields := false, 1
	for _, b := range raw {
		switch b {
		case '"':
			quoted = !quoted
		case ',':
			if !quoted {
				fields++
				if fields > MaxColumns {
					return fmt.Errorf("CSV exceeds %d columns", MaxColumns)
				}
			}
		case '\n':
			if !quoted {
				fields = 1
			}
		}
	}
	c := csv.NewReader(bytes.NewReader(raw))
	header, err := c.Read()
	if err != nil {
		return errors.New("expected a CSV header")
	}
	for _, label := range header {
		if err := r.column(label); err != nil {
			return err
		}
	}
	for {
		row, err := c.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("invalid CSV at data row %d", r.rowOffset+len(r.result.Rows)+1)
		}
		if err := r.addRow(row, nil); err != nil {
			return err
		}
	}
}

// Do not echo decoder errors. They can include private input values.
var invalidJSON = errors.New("expected a JSON result with columns and rows, or an array of flat objects")

func expect(d *json.Decoder, delim json.Delim) bool {
	t, err := d.Token()
	return err == nil && t == delim
}

func (r *reader) json(raw []byte, lines bool) error {
	if lines {
		i := 0
		for line := range bytes.SplitSeq(raw, []byte{'\n'}) {
			i++
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			d := decoder(line)
			if err := r.object(d); err != nil {
				return fmt.Errorf("JSON line %d: %w", i, err)
			}
			if _, err := d.Token(); err != io.EOF {
				return fmt.Errorf("unexpected input after JSON object on line %d", i)
			}
		}
		return nil
	}
	d := decoder(raw)
	start, err := d.Token()
	if r.positionalOnly && start != json.Delim('{') {
		return errors.New("expected positional JSON with columns, rows and truncated")
	}
	if err != nil {
		return invalidJSON
	}
	switch start {
	case json.Delim('['):
		for d.More() {
			if err := r.object(d); err != nil {
				return err
			}
		}
		if !expect(d, ']') {
			return invalidJSON
		}
	case json.Delim('{'):
		if err := r.envelope(d); err != nil {
			return err
		}
	default:
		return invalidJSON
	}
	if _, err = d.Token(); err != io.EOF {
		return errors.New("unexpected data after JSON result")
	}
	return nil
}

func decoder(raw []byte) *json.Decoder {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	return d
}

// The order of envelope fields is immaterial. Read each row separately so
// limits apply even when a producer sends rows before the column definitions.
type envelope struct {
	seen              map[string]bool
	count             int
	budget, estimated int
	limitedBy         string
}

func (r *reader) envelope(d *json.Decoder) error {
	e := envelope{seen: make(map[string]bool), count: -1}
	if err := e.fields(r, d); err != nil {
		return err
	}
	for d.More() {
		if err := r.positional(d); err != nil {
			return err
		}
	}
	return e.finish(r, d, len(r.result.Rows))
}

// Stop at the rows array so the paged reader can resume at a record offset.
func (e *envelope) fields(r *reader, d *json.Decoder) error {
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok {
			return invalidJSON
		}
		if r.positionalOnly && name != "columns" && name != "rows" && name != "row_count" && name != "truncated" {
			var ignored json.RawMessage
			if d.Decode(&ignored) != nil {
				return invalidJSON
			}
			continue
		}
		if e.seen[name] {
			return errors.New("duplicate result field")
		}
		e.seen[name] = true
		switch name {
		case "columns":
			if !expect(d, '[') {
				return invalidJSON
			}
			for d.More() {
				v, err := d.Token()
				s, ok := v.(string)
				if err != nil || !ok {
					return invalidJSON
				}
				if err := r.column(s); err != nil {
					return err
				}
			}
			if !expect(d, ']') {
				return invalidJSON
			}
		case "rows":
			if !expect(d, '[') {
				return invalidJSON
			}
			return nil
		case "truncated":
			v, err := d.Token()
			b, ok := v.(bool)
			if err != nil || !ok {
				return invalidJSON
			}
			r.result.Truncated = b
			r.result.TruncationKnown = true
		case "row_count", "budget", "estimated_tokens":
			v, err := d.Token()
			n, ok := v.(json.Number)
			if err != nil || !ok {
				return invalidJSON
			}
			value, err := strconv.Atoi(n.String())
			if err != nil || value < 0 || name != "row_count" && value == 0 {
				return invalidJSON
			}
			switch name {
			case "row_count":
				e.count = value
			case "budget":
				e.budget = value
			case "estimated_tokens":
				e.estimated = value
			}
		case "limited_by":
			v, err := d.Token()
			by, ok := v.(string)
			if err != nil || !ok || by != "none" && by != "budget" && by != "bytes" && by != "rows" {
				return invalidJSON
			}
			e.limitedBy = by
		default:
			return errors.New("unrecognized result field")
		}
	}
	if !e.seen["rows"] {
		return invalidJSON
	}
	return nil
}

func (e *envelope) finish(r *reader, d *json.Decoder, rows int) error {
	if !expect(d, ']') {
		return invalidJSON
	}
	if err := e.fields(r, d); err != nil {
		return err
	}
	if !expect(d, '}') || !e.seen["columns"] {
		return invalidJSON
	}
	if e.count >= 0 && e.count != rows {
		return errors.New("row_count does not match rows")
	}
	// A budgeted preview must explicitly declare whether it is partial.
	// Never let inconsistent metadata pass as a complete export input.
	if e.budget > 0 || e.estimated > 0 || e.limitedBy != "" {
		if e.estimated == 0 || e.estimated > e.budget || e.limitedBy == "" || e.count < 0 ||
			!e.seen["truncated"] || r.result.Truncated != (e.limitedBy != "none") {
			return errors.New("inconsistent query budget metadata")
		}
	}
	return nil
}

func (r *reader) positional(d *json.Decoder) error {
	if !expect(d, '[') {
		return invalidJSON
	}
	var values []string
	var nulls []bool
	for d.More() {
		if len(values) >= MaxColumns {
			return fmt.Errorf("input exceeds %d columns", MaxColumns)
		}
		s, null, err := r.cell(d, len(values))
		if err != nil {
			return err
		}
		values = append(values, s)
		nulls = append(nulls, null)
	}
	if !expect(d, ']') {
		return invalidJSON
	}
	return r.addRow(values, nulls)
}

// Keep the first object's key order and align later rows by name. Never
// accept duplicate keys or turn an absent field into a SQL NULL.
func (r *reader) object(d *json.Decoder) error {
	if !expect(d, '{') {
		return errors.New("expected a flat JSON object")
	}
	first := r.positions == nil
	if first {
		r.positions = make(map[string]int)
	}
	pos := r.positions
	row := make([]string, len(pos))
	nulls := make([]bool, len(pos))
	seen := make(map[string]bool, len(pos))
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok {
			return invalidJSON
		}
		if seen[name] {
			return fmt.Errorf("duplicate field in row %d", r.rowOffset+len(r.result.Rows)+1)
		}
		seen[name] = true
		if first {
			if err := r.column(name); err != nil {
				return err
			}
			pos[name] = len(row)
			row = append(row, "")
			nulls = append(nulls, false)
		}
		i, ok := pos[name]
		if !ok {
			return fmt.Errorf("unexpected field in row %d", r.rowOffset+len(r.result.Rows)+1)
		}
		row[i], nulls[i], err = r.cell(d, i)
		if err != nil {
			return err
		}
	}
	if !expect(d, '}') {
		return invalidJSON
	}
	if len(seen) != len(pos) {
		return fmt.Errorf("missing field in row %d", r.rowOffset+len(r.result.Rows)+1)
	}
	return r.addRow(row, nulls)
}

func (r *reader) cell(d *json.Decoder, col int) (string, bool, error) {
	value, err := d.Token()
	if err != nil {
		return "", false, invalidJSON
	}
	for len(r.result.Numeric) <= col {
		r.result.Numeric = append(r.result.Numeric, true)
	}
	switch v := value.(type) {
	case nil:
		return "", true, nil
	case json.Number:
		return v.String(), false, nil
	case string:
		r.result.Numeric[col] = false
		return v, false, nil
	case bool:
		r.result.Numeric[col] = false
		return strconv.FormatBool(v), false, nil
	default:
		return "", false, fmt.Errorf("expected a scalar or null in row %d, column %d", r.rowOffset+len(r.result.Rows)+1, col+1)
	}
}
