package db

import (
	"bytes"
	"os"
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

func TestGridBinaryMetadata(t *testing.T) {
	for _, tc := range []struct{ env, query string }{
		{"LAZYDB_TEST_DSN", "SELECT '123'::bytea, '123'::text"},
		{"LAZYDB_TEST_MYSQL_DSN", "SELECT ST_GeomFromText('POINT(0 0)'), '123'"},
		{"LAZYDB_TEST_MARIADB_DSN", "SELECT ST_GeomFromText('POINT(0 0)'), '123'"},
	} {
		t.Run(tc.env, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if dsn == "" {
				t.Skip("set " + tc.env + " to a disposable test database")
			}
			b, err := Open(t.Context(), dsn, true)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			r, err := b.ExecuteQuery(t.Context(), tc.query)
			if err != nil || !r.IsBinary(0, 0) || r.IsBinary(0, 1) {
				t.Fatalf("interactive query lost binary metadata: %v", err)
			}
		})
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

func TestBinaryPrefixBounded(t *testing.T) {
	src := &QueryResult{
		Rows:   [][]string{{"0xff", "0xff11", `\x00ff`, "0xabzz", "0x123", `\xprivate`}},
		binary: [][]binaryEncoding{{rawBytes, hexBytes, postgresBytea, hexBytes, hexBytes, postgresBytea}},
	}
	for col, want := range []byte{'0', 0xff, 0, 0xab} {
		b, size, err := src.BinaryPrefix(0, col, 1)
		if err != nil || !bytes.Equal(b, []byte{want}) || size != []int{4, 2, 2, 2}[col] {
			t.Fatalf("column %d: %x, size %d, %v", col, b, size, err)
		}
	}
	// The preview never decodes omitted bytes. Full exports still must.
	for col := 3; col <= 5; col++ {
		if _, err := src.BinaryBytes(0, col); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("invalid full binary accepted or disclosed")
		}
	}
}
