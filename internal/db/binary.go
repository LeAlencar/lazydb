package db

import (
	"encoding/hex"
	"errors"
	"math"
	"slices"
	"strings"
)

// The display string alone is ambiguous. A SQLite BLOB can itself contain
// the literal bytes "0xff", while other BLOBs are displayed as hex.
type binaryEncoding uint8

const (
	rawBytes binaryEncoding = iota + 1
	hexBytes
	postgresBytea
)

// These driver types can deliver valid UTF-8 bytes that are still opaque.
// Only called for []byte values (SQL Server BIT, for example, is a bool).
func rawByteType(name string) bool {
	switch name {
	case "BIT", "GEOMETRY", "GEOGRAPHY", "HIERARCHYID", "VECTOR":
		return true
	}
	return false
}

// BinaryBytes reconstructs a non-NULL binary cell from its recorded encoding.
// Never include a decoder error in a report, as it may contain input bytes.
func (r *QueryResult) BinaryBytes(row, col int) ([]byte, error) {
	data, _, err := r.BinaryPrefix(row, col, math.MaxInt)
	return data, err
}

// BinaryPrefix decodes at most limit bytes and returns the full byte count
// implied by the encoding. Bytes beyond the preview are never decoded.
func (r *QueryResult) BinaryPrefix(row, col, limit int) ([]byte, int, error) {
	if !r.IsBinary(row, col) || r.IsNull(row, col) {
		return nil, 0, errors.New("expected a non-NULL binary cell")
	}
	value := r.Rows[row][col]
	limit = max(0, limit)
	switch r.binary[row][col] {
	case rawBytes:
		return []byte(value[:min(limit, len(value))]), len(value), nil
	case postgresBytea:
		if !strings.HasPrefix(value, `\x`) {
			return nil, 0, errors.New("PostgreSQL bytea requires hex output")
		}
	case hexBytes:
		if !strings.HasPrefix(value, "0x") {
			return nil, 0, errors.New("missing binary prefix")
		}
	default:
		return nil, 0, errors.New("unknown binary encoding")
	}
	value = value[2:]
	size := len(value) / 2
	b, err := hex.DecodeString(value[:2*min(limit, size)])
	if err != nil || len(value)%2 != 0 {
		return nil, 0, errors.New("invalid binary encoding")
	}
	return b, size, nil
}

// ClearBinaryColumns marks replacements as text on a shallow copy of a
// result, leaving the original rows and any shared encodings untouched.
func (r *QueryResult) ClearBinaryColumns(selected []bool) {
	r.binary = slices.Clone(r.binary)
	for i, encodings := range r.binary {
		r.binary[i] = slices.Clone(encodings)
		for j := range encodings {
			if selected[j] {
				r.binary[i][j] = 0
			}
		}
	}
}
