package render

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestSQLMultipleRangesAndCarets(t *testing.T) {
	const name = "東京e\u0301👩‍💻"
	const sql = name + "\n" + name
	selected := []SQLRange{{0, len(name)}, {len(name) + 1, len(sql)}}
	for _, width := range []int{8, 24} {
		styled, anchor := EditorSQLSelection(sql, width, 1, 0, SQLSelection{}, selected...)
		plain, _ := EditorSQL(sql, width, -1, 0)
		if anchor == 0 || len(styled) != len(plain) {
			t.Fatalf("lost anchor or changed wrapping: %q", styled)
		}
		for i := range styled {
			if plain[i] == styled[i] || ansi.Strip(plain[i]) != ansi.Strip(styled[i]) || ansi.StringWidth(styled[i]) > width {
				t.Fatalf("incorrect selection on row %d: %q", i, styled[i])
			}
		}
		if text := ansi.Strip(strings.Join(styled, "\n")); strings.Count(text, "👩‍💻") != 2 || strings.Count(text, "e\u0301") != 2 {
			t.Fatalf("split a grapheme: %q", text)
		}
	}

	const short = "1234\n5678"
	ranges := []SQLRange{{4, 4}, {9, 9}}
	lines, anchor := EditorSQLSelection(short, 8, 0, 4, SQLSelection{}, ranges...)
	if len(lines) != 4 || anchor != 1 || !strings.Contains(lines[1], "\x1b[7m") || !strings.Contains(lines[3], "\x1b[7m") {
		t.Fatalf("missing wrapped caret or wrong scroll anchor: %q, %d", lines, anchor)
	}
	passive, at := PassiveEditorSQL(short, 8, 0, 4, ranges...)
	if len(passive) != len(lines) || at != anchor || strings.Contains(strings.Join(passive, ""), "\x1b[7m") {
		t.Fatal("blur lost the viewport or left a caret visible")
	}
	if row, col := SQLPosition(short, 8, 0, 4, 5, 2, ranges...); row != 1 || col != 1 {
		t.Fatalf("cursor wrap broke hit testing: %d,%d", row, col)
	}
}
