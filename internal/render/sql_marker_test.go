package render

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestSQLMarkerCells(t *testing.T) {
	for _, tc := range []struct {
		src                   string
		width, column, row, x int
	}{
		{"a\t東京e\u0301x", 30, 3, 0, 9},  // tab occupies four cells
		{"a\t東京e\u0301x", 30, 6, 0, 13}, // combining mark in é
		{"a\t東京e\u0301x", 30, 7, 0, 14},
		{"abcd an_identifier", 18, 6, 1, 4}, // token wraps as a unit
		{"1234\nnext", 8, 5, 1, 4},          // wrapped newline
		{"1234", 8, 5, 1, 4},                // wrapped end of input
		{"123", 8, 4, 0, 7},
	} {
		for _, hidden := range []bool{false, true} {
			c := SQLCursor{Line: 0, Hidden: hidden, Marker: SQLMarker{Line: 1, Column: tc.column, Message: "SQL syntax error", Reveal: true}}
			rows, anchor := c.Draw(tc.src, tc.width, SQLSelection{EndCol: 12})
			for i, row := range rows {
				rows[i] = ansi.Strip(row)
				if ansi.StringWidth(row) > tc.width {
					t.Errorf("overflow: %q", rows[i])
				}
			}
			if anchor != tc.row || len(rows) <= anchor+1 || strings.IndexByte(rows[anchor+1], '^') != tc.x {
				t.Fatalf("%+v: anchor %d, lines %q", tc, anchor, rows)
			}
			if line, col := c.Position(tc.src, tc.width, 0, anchor+1); line != 0 || col != tc.column-1 {
				t.Errorf("annotation click: %d,%d", line, col)
			}
			if strings.Contains(tc.src, "next") {
				if line, col := c.Position(tc.src, tc.width, 5, anchor+2); line != 1 || col != 1 {
					t.Errorf("click below annotation: %d,%d", line, col)
				}
			}
		}
	}
}
