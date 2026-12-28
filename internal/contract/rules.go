package contract

import (
	"encoding/binary"
	"strings"
)

const (
	MaxNumberBytes = 64 << 10
	MaxUniqueKeys  = 250_000
	MaxUniqueBytes = 16 << 20
)

// Only one row's operands are needed. Numeric columns use the same exact
// equivalence for allowed values, comparisons and uniqueness.
type scalar struct {
	text   string
	number *decimal
	null   bool
}

func (col *column) checkValue(text string, null, binaryCell bool) (scalar, string) {
	if null {
		if !col.nullable {
			return scalar{}, "nullable"
		}
		return scalar{null: true}, ""
	}
	if !col.accepts(text, binaryCell) {
		return scalar{}, "type"
	}
	v := scalar{text: text}
	if col.numeric {
		if len(text) > MaxNumberBytes {
			return scalar{}, "number_limit"
		}
		v.number = parseDecimal(text)
		if col.min != nil && v.number.compare(col.min) < 0 || col.max != nil && v.number.compare(col.max) > 0 {
			return scalar{}, "range"
		}
		v.text = v.number.key()
	}
	if col.allowed != nil && !col.allowed[v.text] {
		return scalar{}, "allowed"
	}
	return v, ""
}

type comparison struct {
	left, right int
	op          string
}

func (c comparison) matches(values []scalar) bool {
	a, b := values[c.left], values[c.right]
	if a.null || b.null {
		return true
	}
	var n int
	if a.number != nil {
		n = a.number.compare(b.number)
	} else {
		n = strings.Compare(a.text, b.text)
	}
	switch c.op {
	case "=":
		return n == 0
	case "!=":
		return n != 0
	case "<":
		return n < 0
	case "<=":
		return n <= 0
	case ">":
		return n > 0
	case ">=":
		return n >= 0
	}
	return false
}

// Bound both map overhead and key storage across ALL rules. The map owns
// copies of just the encoded tuples, never references into previous batches.
type keyIndex struct {
	seen         []map[string]bool
	count, bytes int
	buf          []byte
}

func newKeyIndex(n int) keyIndex {
	index := keyIndex{seen: make([]map[string]bool, n)}
	for i := range index.seen {
		index.seen[i] = make(map[string]bool)
	}
	return index
}

func (idx *keyIndex) add(k int, key []int, values []scalar) string {
	for _, j := range key {
		if values[j].null {
			return ""
		}
	}
	idx.buf = idx.buf[:0]
	for _, j := range key {
		// Length prefixes distinguish empty components and embedded separators.
		s := values[j].text
		idx.buf = binary.AppendUvarint(idx.buf, uint64(len(s)))
		if len(s) > MaxUniqueBytes-len(idx.buf) {
			return "unique_limit"
		}
		idx.buf = append(idx.buf, s...)
	}
	if idx.seen[k][string(idx.buf)] {
		return "unique"
	}
	if idx.count >= MaxUniqueKeys || len(idx.buf) > MaxUniqueBytes-idx.bytes {
		return "unique_limit"
	}
	idx.seen[k][string(idx.buf)] = true
	idx.count++
	idx.bytes += len(idx.buf)
	return ""
}
