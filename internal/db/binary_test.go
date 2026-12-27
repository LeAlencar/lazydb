package db

import (
	"bytes"
	"strings"
	"testing"
)

func TestLimitedResultPreservesSource(t *testing.T) {
	src := &QueryResult{
		Rows:   [][]string{{"x", ""}, {"y", ""}},
		Nulls:  [][]bool{{false, true}, {false, true}},
		binary: [][]binaryEncoding{{rawBytes}, {rawBytes}},
	}
	first, cut := src.Limited(1)
	if !cut || !first.Truncated || len(first.Rows) != 1 || !first.IsBinary(0, 0) || !first.IsNull(0, 1) ||
		first.IsBinary(1, 0) || first.IsNull(1, 1) || src.Truncated || len(src.Rows) != 2 || !src.IsBinary(1, 0) || !src.IsNull(1, 1) {
		t.Fatal("row limit lost or mutated cell metadata")
	}
	if again, cut := first.Limited(1); cut || !again.Truncated {
		t.Fatal("exact fit must preserve upstream truncation without a local cut")
	}
}

func TestBinaryBytesAndTextReplacements(t *testing.T) {
	encodings := []binaryEncoding{rawBytes, hexBytes, postgresBytea}
	src := &QueryResult{
		Rows:   [][]string{{"0xff", "0xff", `\x00ff`}, {"", "0x", `\x`}},
		binary: [][]binaryEncoding{encodings, encodings},
	}
	for j, want := range [][]byte{[]byte("0xff"), {0xff}, {0, 0xff}} {
		if got, err := src.BinaryBytes(0, j); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("column %d: %x, %v", j, got, err)
		}
		if got, err := src.BinaryBytes(1, j); err != nil || len(got) != 0 {
			t.Fatalf("empty column %d: %x, %v", j, got, err)
		}
	}
	masked := *src
	masked.ClearBinaryColumns([]bool{true, false, true})
	for i := range src.Rows {
		if !src.IsBinary(i, 0) || !src.IsBinary(i, 2) || masked.IsBinary(i, 0) || masked.IsBinary(i, 2) || !masked.IsBinary(i, 1) {
			t.Fatal("mask changed shared binary metadata or lost an unmasked column")
		}
	}
	for _, value := range []string{"private", `\xprivate`} {
		src.Rows[0][2] = value
		if _, err := src.BinaryBytes(0, 2); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("unsupported bytea should fail without revealing values")
		}
	}
}
