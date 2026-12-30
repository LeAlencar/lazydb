package main

import (
	"bufio"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSmallReports(t *testing.T) {
	for _, rows := range []int{512, 513} {
		dir := t.TempDir()
		if _, err := produce(t.Context(), dir, rows, true); err != nil {
			t.Fatal(err)
		}
		// Reuse the same three names after cancellation.
		if _, err := produce(t.Context(), dir, rows, false); err != nil {
			t.Fatal(err)
		}
		if _, _, err := verify(t.Context(), dir, rows); err != nil {
			t.Fatal(err)
		}
		if err := checkRows(t.Context(), dir, rows); err != nil {
			t.Fatal(err)
		}
		if _, _, err := verify(t.Context(), dir, rows-1); err == nil {
			t.Fatal("accepted the wrong manifest row count")
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := checkRows(ctx, dir, rows); !errors.Is(err, context.Canceled) {
			t.Fatal("row scan ignored cancellation", err)
		}
	}
}

func TestReportRowsFromDifferentQueries(t *testing.T) {
	// Two valid reports with identical IDs, counts and masks must still
	// fail the cross-format check if the tokens came from separate queries.
	const rows = 513
	first, second := t.TempDir(), t.TempDir()
	for _, dir := range []string{first, second} {
		if _, err := produce(t.Context(), dir, rows, false); err != nil {
			t.Fatal(err)
		}
	}
	csv, err := os.Open(filepath.Join(first, "rows.csv"))
	if err != nil {
		t.Fatal(err)
	}
	defer csv.Close()
	html, err := os.Open(filepath.Join(second, "rows.html"))
	if err != nil {
		t.Fatal(err)
	}
	defer html.Close()
	if err := compareRows(t.Context(), csv, html, rows); err == nil {
		t.Fatal("accepted files from separate queries")
	}
}

func TestReportDamage(t *testing.T) {
	const rows = 513
	for _, tc := range []struct{ file, marker, replacement string }{
		{"rows.csv", `"1",`, `"2",`},
		{"rows.csv", "[REDACTED]", "private-01"},
		{"rows.html", "[REDACTED]", "private-01"},
		{"rows.html", ">513</td>", ">512</td>"},
		{"rows.html", "513 rows", "512 rows"},
	} {
		t.Run(tc.file+tc.marker, func(t *testing.T) {
			dir := t.TempDir()
			if _, err := produce(t.Context(), dir, rows, false); err != nil {
				t.Fatal(err)
			}
			// Same-size edits must fail both independent checks.
			f, err := os.OpenFile(filepath.Join(dir, tc.file), os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			var offset int64
			s := bufio.NewScanner(f)
			for s.Scan() {
				if i := strings.Index(s.Text(), tc.marker); i >= 0 {
					if _, err := f.WriteAt([]byte(tc.replacement), offset+int64(i)); err != nil {
						t.Fatal(err)
					}
					break
				}
				offset += int64(len(s.Bytes()) + 1)
			}
			if _, _, err := verify(t.Context(), dir, rows); err == nil {
				t.Fatal("manifest verification missed changed bytes")
			}
			if err := checkRows(t.Context(), dir, rows); err == nil {
				t.Fatal("row comparison missed damaged record")
			}
		})
	}
}

func TestReportWorkloadBounds(t *testing.T) {
	for _, args := range [][]string{nil, {"--full", "export", "10000", "."},
		{"--full", "export", "256", "/tmp"}, {"--full", "export", "1000001", "/tmp"},
		{"--full", "deliver", "1000001", "/tmp"}, {"--full", "deliver", "513", "."},
		{"--full", "other", "513", "/tmp"}} {
		if _, err := workloadSize(args); err == nil {
			t.Fatal("accepted", args)
		}
	}
	for _, n := range []string{"513", "10000", "1000000"} {
		for _, phase := range []string{"export", "deliver"} {
			if _, err := workloadSize([]string{"--full", phase, n, "/tmp"}); err != nil {
				t.Fatal(err)
			}
		}
	}
}
