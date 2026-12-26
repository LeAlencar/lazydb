package render

import (
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestSQLSelectionAcrossWraps(t *testing.T) {
	const sql = "SELECT '東京', total\nFROM orders\nWHERE id = 42"
	selected := SQLSelection{StartLine: 0, StartCol: 8, EndLine: 1, EndCol: 4}
	for _, width := range []int{9, 18, 80} {
		plain, caret := EditorSQL(sql, width, 1, 4)
		styled, got := EditorSQLSelection(sql, width, 1, 4, selected)
		if len(styled) != len(plain) || caret != got {
			t.Fatalf("selection changed layout at width %d", width)
		}
		changed := 0
		for i := range plain {
			if ansi.Strip(styled[i]) != ansi.Strip(plain[i]) {
				t.Fatalf("selection changed SQL at width %d", width)
			}
			if styled[i] != plain[i] {
				changed++
			}
		}
		if changed < 2 || styled[len(styled)-1] != plain[len(plain)-1] {
			t.Fatalf("incorrect selection span at width %d", width)
		}
	}
}
