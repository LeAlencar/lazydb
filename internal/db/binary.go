package db

import (
	"encoding/hex"
	"errors"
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
	if !r.IsBinary(row, col) || r.IsNull(row, col) {
		return nil, errors.New("expected a non-NULL binary cell")
	}
	value := r.Rows[row][col]
	switch r.binary[row][col] {
	case rawBytes:
		return []byte(value), nil
	case postgresBytea:
		if !strings.HasPrefix(value, `\x`) {
			return nil, errors.New("PostgreSQL bytea requires hex output")
		}
	case hexBytes:
		if !strings.HasPrefix(value, "0x") {
			return nil, errors.New("missing binary prefix")
		}
	}
	b, err := hex.DecodeString(value[2:])
	if err != nil {
		return nil, errors.New("invalid binary encoding")
	}
	return b, nil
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
