package db

import (
	"bytes"
	"strings"
	"testing"
)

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
