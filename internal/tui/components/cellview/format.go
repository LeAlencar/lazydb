// Package cellview displays a bounded snapshot of one already loaded cell.
package cellview

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
)

const (
	maxText   = 64 << 10
	maxBinary = 4 << 10
	maxPretty = 256 << 10
	maxDepth  = 32
	maxTokens = 4096
)

// Cut before quoting or parsing. Avoid splitting a valid multibyte rune.
// Invalid bytes inside the prefix remain visible as escapes in quoted text.
func prefix(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for i := limit; i > 0 && i > limit-utf8.UTFMax; i-- {
		if utf8.RuneStart(s[i]) {
			_, n := utf8.DecodeRuneInString(s[i:])
			if i+n > limit {
				return s[:i]
			}
			break
		}
	}
	return s[:limit]
}

// New only sees the grid's current data, after any projection and masking.
// Keep the original result identity so the host can retire stale previews.
func New(data *db.QueryResult, row, col, offset int) *Model {
	if data == nil || row < 0 || row >= len(data.Rows) || col < 0 || col >= len(data.Columns) || col >= len(data.Rows[row]) {
		return nil
	}
	m := &Model{source: data, field: fmt.Sprintf("row %d  #%d %s", row+offset+1, col+1, escaped(prefix(data.Columns[col], 128)))}
	switch {
	case data.IsNull(row, col):
		m.mode, m.text, m.size = "SQL NULL", "SQL NULL", -1
	case data.IsBinary(row, col):
		m.mode = "Hex"
		b, size, err := data.BinaryPrefix(row, col, maxBinary)
		if err != nil {
			m.size, m.text = -1, "Binary encoding unavailable"
			break
		}
		m.size, m.cut = size, size > len(b)
		m.text = hexView(b)
	default:
		raw := data.Rows[row][col]
		short := prefix(raw, maxText)
		m.size, m.cut = len(raw), len(short) < len(raw)
		m.mode, m.text = "Text", strconv.Quote(short)
		if !m.cut {
			m.format(short)
		}
	}
	return m
}

func hexView(b []byte) string {
	if len(b) == 0 {
		return "Empty binary"
	}
	// Four bytes per row fit even the offline viewer's 24-column minimum.
	var out strings.Builder
	for i := 0; i < len(b); i += 4 {
		if i != 0 {
			out.WriteByte('\n')
		}
		fmt.Fprintf(&out, "%04x  % x", i, b[i:min(i+4, len(b))])
	}
	return out.String()
}

// Only the formatter may introduce line breaks. Preserve printable syntax
// and escape terminal controls and invisible formatting characters.
func escaped(s string) string {
	var out strings.Builder
	for _, r := range s {
		if unicode.IsPrint(r) {
			out.WriteRune(r)
		} else {
			q := strconv.QuoteRune(r)
			out.WriteString(q[1 : len(q)-1])
		}
	}
	return out.String()
}

func (m *Model) format(raw string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return
	}
	var pretty string
	switch s[0] {
	case '{', '[':
		m.kind = "JSON"
		if utf8.ValidString(raw) {
			pretty = prettyJSON(raw)
		}
	case '<':
		m.kind = "XML"
		if utf8.ValidString(raw) {
			pretty = prettyXML(raw)
		}
	default:
		return
	}
	if pretty == "" || len(pretty) > maxPretty {
		m.warning = m.kind + " skipped"
		return
	}
	m.pretty, m.mode = pretty, m.kind
}

// Validate depth and token count before growing indentation. Indent works
// on the source bytes so duplicate keys, order and number spelling survive.
func prettyJSON(raw string) string {
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	depth := 0
	for count := 0; ; count++ {
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil || count >= maxTokens {
			return ""
		}
		switch token {
		case json.Delim('{'), json.Delim('['):
			depth++
			if depth > maxDepth {
				return ""
			}
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
	}
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(raw), "", "  "); err != nil || out.Len() > maxPretty {
		return ""
	}
	// Raw line breaks are formatting. JSON strings must escape them.
	lines := strings.Split(out.String(), "\n")
	for i := range lines {
		lines[i] = escaped(lines[i])
	}
	return strings.Join(lines, "\n")
}

// Use strict XML tokens to check nesting, but display the original lexemes,
// including namespace prefixes and character references. No DTDs, custom
// entities, external charset readers or stylesheet processing.
func prettyXML(raw string) string {
	d := xml.NewDecoder(strings.NewReader(raw))
	var out strings.Builder
	depth, root := 0, false
	for count := 0; ; count++ {
		start := d.InputOffset()
		token, err := d.Token()
		if err == io.EOF && root && depth == 0 {
			return out.String()
		}
		if err != nil || count >= maxTokens {
			return ""
		}
		indent := depth
		switch v := token.(type) {
		case xml.StartElement:
			if depth == maxDepth || depth == 0 && root {
				return ""
			}
			seen := make(map[xml.Name]bool, len(v.Attr))
			for _, a := range v.Attr {
				if seen[a.Name] {
					return ""
				}
				seen[a.Name] = true
			}
			depth++
			root = true
		case xml.EndElement:
			depth--
			indent = depth
			if start == d.InputOffset() { // synthetic end of <empty/>
				continue
			}
		case xml.CharData:
			if len(bytes.TrimSpace(v)) == 0 {
				continue
			}
			if depth == 0 {
				return ""
			}
		case xml.ProcInst:
			if start != 0 || v.Target != "xml" {
				return ""
			}
		case xml.Directive:
			return ""
		}
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(strings.Repeat("  ", indent))
		out.WriteString(escaped(raw[start:d.InputOffset()]))
		if out.Len() > maxPretty {
			return ""
		}
	}
}
