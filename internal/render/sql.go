package render

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/rivo/uniseg"
)

var keywords = func() map[string]bool {
	words := strings.Fields(`
		SELECT FROM WHERE INSERT UPDATE DELETE CREATE DROP ALTER TABLE INTO VALUES
		SET AND OR NOT NULL IS IN LIKE ILIKE ORDER BY GROUP HAVING LIMIT OFFSET JOIN
		LEFT RIGHT INNER OUTER CROSS FULL LATERAL USING ON AS DISTINCT CASE WHEN THEN
		ELSE END BEGIN COMMIT ROLLBACK WITH RECURSIVE UNION ALL EXISTS BETWEEN ASC
		DESC TRUE FALSE RETURNING CONFLICT DO NOTHING DEFAULT EXPLAIN ANALYZE INDEX
		UNIQUE PRIMARY KEY REFERENCES OVER PARTITION FILTER WINDOW NULLS LAST FIRST
		FETCH ONLY EXCEPT INTERSECT CAST ARRAY ANY SOME VIEW MATERIALIZED SCHEMA
		TRUNCATE IF CASCADE FOR TO SHOW INTERVAL TIME ZONE AT`)
	m := make(map[string]bool, len(words))
	for _, word := range words {
		m[word] = true
	}
	return m
}()

var tokenPattern = regexp.MustCompile(`^(?:--[^\n]*|/\*|[eE]?'|"|\$(?:[\pL_][\pL\pN_]*)?\$|\$[0-9]+|[\pL_][\pL\pN_$]*|[0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?|[ \t]+|(?s:.))`)

// nextToken is a display lexer only. Execution always uses the original input.
func nextToken(s string) (string, lipgloss.Style) {
	t := theme.Active
	style := lipgloss.NewStyle()
	v := tokenPattern.FindString(s)
	switch {
	case v == "/*":
		i, depth := 2, 1
		for i < len(s) && depth > 0 {
			switch {
			case strings.HasPrefix(s[i:], "/*"):
				depth++
				i += 2
			case strings.HasPrefix(s[i:], "*/"):
				depth--
				i += 2
			default:
				i++
			}
		}
		return s[:i], style.Foreground(t.Muted).Italic(theme.Italic)
	case strings.HasPrefix(v, "--"):
		style = style.Foreground(t.Muted).Italic(theme.Italic)
	case strings.HasSuffix(v, "'") || v == "\"":
		quote := v[len(v)-1]
		i := len(v)
		for i < len(s) {
			if len(v) == 2 && s[i] == '\\' && i+1 < len(s) {
				i += 2
				continue
			}
			i++
			if s[i-1] == quote {
				if i < len(s) && s[i] == quote {
					i++
					continue
				}
				break
			}
		}
		return s[:i], style.Foreground(t.Success)
	case len(v) > 1 && v[0] == '$' && strings.HasSuffix(v, "$"):
		end := strings.Index(s[len(v):], v)
		if end < 0 {
			end = len(s)
		} else {
			end += 2 * len(v)
		}
		return s[:end], style.Foreground(t.Success)
	case keywords[strings.ToUpper(v)]:
		style = style.Foreground(t.Primary).Bold(theme.Bold)
	case v[0] == '$' || (v[0] >= '0' && v[0] <= '9'):
		style = style.Foreground(t.Warning)
	case strings.HasPrefix(s[len(v):], "("):
		r, _ := utf8.DecodeRuneInString(v)
		if unicode.IsLetter(r) || r == '_' {
			style = style.Foreground(t.Secondary)
		}
	}
	return v, style
}

// SQL wraps at grapheme boundaries and returns the visual row of the cursor.
// Pass -1 as cursorLine for a read-only listing.
func SQL(src string, width int, colors bool, cursorLine, cursorCol int) ([]string, int) {
	return drawSQL(src, width, colors, SQLCursor{Line: cursorLine, Col: cursorCol}, nil, false, SQLSelection{})
}

// SQLCursor describes both rendering and hit testing of the same listing.
// The cursor is zero-based. Marker coordinates follow driver diagnostics.
type SQLCursor struct {
	Line, Col int
	Hidden    bool
	Ranges    []SQLRange
	Marker    SQLMarker
}

// SQLMarker is a one-based logical location with a fixed, display-safe
// explanation. Its zero value adds no annotation.
type SQLMarker struct {
	Line, Column int
	Message      string
	Reveal       bool
}

func (c SQLCursor) Draw(src string, width int, selection SQLSelection) ([]string, int) {
	return drawSQL(src, width, true, c, nil, true, selection)
}

type sqlHit struct {
	x, y      int
	line, col int
}

// SQLPosition maps a cell in the full, wrapped SQL listing (including its
// gutter) to a zero-based logical line and rune column. The current cursor
// matters because an end-of-line caret can occupy a continuation row.
func SQLPosition(src string, width, cursorLine, cursorCol, x, y int, ranges ...SQLRange) (int, int) {
	return SQLCursor{Line: cursorLine, Col: cursorCol, Ranges: ranges}.Position(src, width, x, y)
}

func (c SQLCursor) Position(src string, width, x, y int) (int, int) {
	hit := sqlHit{x: x, y: y}
	drawSQL(src, width, false, c, &hit, true, SQLSelection{})
	return hit.line, hit.col
}

// EditorSQL uses spaces instead of rules in the gutter. Its width is
// identical to the CLI listing so both paths share caret hit testing.
func EditorSQL(src string, width, cursorLine, cursorCol int) ([]string, int) {
	return EditorSQLSelection(src, width, cursorLine, cursorCol, SQLSelection{})
}

// SQLSelection is a half-open range in logical lines and rune columns.
// The zero value leaves the listing unselected.
type SQLSelection struct {
	StartLine, StartCol, EndLine, EndCol int
}

func (s SQLSelection) covers(row, col, size int) bool {
	return (row > s.StartLine || row == s.StartLine && col+size > s.StartCol) &&
		(row < s.EndLine || row == s.EndLine && col < s.EndCol)
}

// SQLRange uses half-open byte offsets into the editor's LF-normalized text.
// An empty range draws an insertion cursor. Ranges must be in source order.
type SQLRange struct{ Start, End int }

// With multiple ranges, the logical cursor is only the scroll anchor.
func EditorSQLSelection(src string, width, cursorLine, cursorCol int, selection SQLSelection, ranges ...SQLRange) ([]string, int) {
	return SQLCursor{Line: cursorLine, Col: cursorCol, Ranges: ranges}.Draw(src, width, selection)
}

// PassiveEditorSQL keeps the focused editor's wrapping and scroll anchor,
// including a caret wrapped onto an empty row, without drawing a second cursor.
func PassiveEditorSQL(src string, width, cursorLine, cursorCol int, ranges ...SQLRange) ([]string, int) {
	return SQLCursor{Line: cursorLine, Col: cursorCol, Hidden: true, Ranges: ranges}.Draw(src, width, SQLSelection{})
}

func drawSQL(src string, width int, colors bool, cursor SQLCursor, hit *sqlHit, flat bool, selection SQLSelection) ([]string, int) {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	length, ranges := len(src), cursor.Ranges
	digits := len(strconv.Itoa(strings.Count(src, "\n") + 1))
	gutterWidth := digits + 3
	available := max(2, width-gutterWidth)
	var lines []string
	var line strings.Builder
	var row, col, used, caret int
	gutter := func(continued bool) {
		if hit != nil && hit.y == len(lines) {
			hit.line, hit.col = row, col
		}
		number := fmt.Sprintf("%*d", digits, row+1)
		if continued {
			number = strings.Repeat(" ", digits)
		}
		label := number + " │ "
		if flat {
			label = " " + number + "  "
		}
		fg := theme.Active.Muted
		if row == cursor.Line && !cursor.Hidden {
			fg = theme.Active.Primary
		}
		line.WriteString(paint(label, fg, false, colors))
	}
	// Record the cell only after deciding whether the grapheme wraps.
	// The annotation occupies a display row, never a source character.
	mark := cursor.Marker
	markX, markRow := -1, -1
	flush := func() {
		lines = append(lines, line.String())
		if markX >= 0 {
			markRow = len(lines) - 1
			if hit != nil && hit.y == len(lines) {
				hit.line, hit.col = mark.Line-1, mark.Column-1
			}
			lines = append(lines, paint(mark.annotation(markX, width), theme.Active.Error, false, colors))
			markX = -1
		}
		line.Reset()
		used = 0
	}
	gutter(false)
	for src != "" {
		token, style := nextToken(src)
		// Prefer a break before a word to splitting an identifier in two.
		if used > 0 && !strings.ContainsAny(token, "\n\t") {
			tokenWidth := uniseg.StringWidth(token)
			if tokenWidth <= available && used+tokenWidth > available {
				flush()
				gutter(true)
			}
		}
		var span strings.Builder
		selected := false
		write := func() {
			if span.Len() == 0 {
				return
			}
			if selected {
				line.WriteString(style.Background(theme.Active.Selected).Underline(len(cursor.Ranges) > 0).Render(span.String()))
			} else if colors {
				line.WriteString(style.Render(span.String()))
			} else {
				line.WriteString(span.String())
			}
			span.Reset()
		}
		// A display token can end inside a combining or ZWJ sequence.
		// Consume the complete cluster before asking for another token.
		gr := uniseg.NewGraphemes(src)
		for end := len(src) - len(token); len(src) > end && gr.Next(); {
			s, w := gr.Str(), gr.Width()
			offset := length - len(src)
			src = src[len(s):]
			n := utf8.RuneCountInString(s)
			active := row == cursor.Line && col <= cursor.Col && cursor.Col < col+n
			block, covered := active, selection.covers(row, col, n)
			if len(cursor.Ranges) != 0 {
				for len(ranges) > 0 && ranges[0].End <= offset && ranges[0].Start < offset {
					ranges = ranges[1:]
				}
				covered = len(ranges) > 0 && ranges[0].Start <= offset
				block = covered && (ranges[0].Start == ranges[0].End || s == "\n")
				covered = covered && !cursor.Hidden
			}
			if s == "\t" {
				s, w = "    ", 4
			}
			if s == "\n" {
				w = 1
			} else if w == 0 {
				s = Cell(s)
				w = uniseg.StringWidth(s)
			}
			marked := row+1 == mark.Line && col < mark.Column && mark.Column <= col+n
			if used+w > available && (s != "\n" || block || marked) {
				write()
				flush()
				gutter(true)
			}
			if marked {
				markX = gutterWidth + used
			}
			// Advance only after a complete grapheme. Either cell of a wide
			// character places the cursor at the same insertion point.
			if hit != nil && hit.y == len(lines) && s != "\n" && gutterWidth+used+w <= hit.x {
				hit.col = col + n
			}
			if active {
				caret = len(lines)
			}
			if block && !cursor.Hidden {
				write()
				ch := s
				if ch == "\n" {
					ch = " "
				}
				line.WriteString(lipgloss.NewStyle().Reverse(true).Render(ch))
			} else if s != "\n" {
				if covered != selected {
					write()
					selected = covered
				}
				span.WriteString(s)
			}
			col += n
			used += w
			if s == "\n" {
				write()
				flush()
				row++
				col = 0
				gutter(false)
			}
		}
		write()
	}
	atEnd := row == cursor.Line && col == cursor.Col
	markedEnd := row+1 == mark.Line && col+1 == mark.Column
	cursorEnd := atEnd || len(ranges) > 0 && ranges[len(ranges)-1].Start == length
	if markedEnd || cursorEnd {
		if used >= available {
			flush()
			gutter(true)
		}
		if atEnd {
			caret = len(lines)
		}
		if markedEnd {
			markX = gutterWidth + used
		}
		if !cursor.Hidden && cursorEnd {
			line.WriteString(lipgloss.NewStyle().Reverse(true).Render(" "))
		}
	}
	flush()
	if mark.Reveal && markRow >= 0 {
		caret = markRow
	}
	return lines, caret
}

// Keep the caret at the exact cell even when the explanation only fits on
// the left. The results pane also contains the full message and guidance.
func (m SQLMarker) annotation(x, width int) string {
	label := m.Message
	size := uniseg.StringWidth(label)
	if size+2 <= width-x {
		return strings.Repeat(" ", x) + "^ " + label
	}
	if size+1 <= x {
		return strings.Repeat(" ", x-size-1) + label + " ^"
	}
	if x+7 <= width {
		return strings.Repeat(" ", x) + "^ Error"
	}
	if x >= 6 {
		return strings.Repeat(" ", x-6) + "Error ^"
	}
	return strings.Repeat(" ", x) + "^"
}
