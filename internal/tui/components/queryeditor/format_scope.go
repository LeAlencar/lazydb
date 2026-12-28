package queryeditor

import (
	"errors"
	"strings"
)

var errFormatSelection = errors.New("Select one complete statement or move the cursor into it.")

// Scan from the start of the draft, even for an explicit selection. Text
// that looks like SQL may be inside a literal, comment or procedural block.
// Leave leading and trailing trivia outside the replacement.
func formatScope(sql, driver string, lo, hi int) (int, int, error) {
	selected := lo != hi
	first, last, depth := -1, 0, 0
	var verb string
	for i := 0; ; {
		rest := strings.TrimLeft(sql[i:], " \t\r\n")
		i = len(sql) - len(rest)
		if rest == "" || rest[0] == ';' {
			// As with F6, a caret just after a delimiter still belongs
			// to that statement unless the next one starts immediately.
			after := !selected && lo == i+1 && (len(rest) <= 1 || rest[1] <= ' ')
			if lo <= i || after || !selected && lo == len(sql) && formatTrivia(rest[1:], driver) {
				if first < 0 || selected && (lo > first || hi < last) {
					return 0, 0, formatError(sql, lo, errFormatSelection)
				}
				if !selected && lo < first && strings.ContainsAny(sql[lo:first], "\r\n") {
					return 0, 0, formatError(sql, lo, errFormatSelection)
				}
				if rest != "" && (!selected || hi > i) {
					if selected && !formatTrivia(sql[i+1:hi], driver) {
						return 0, 0, formatError(sql, i+1, errFormatSelection)
					}
					last = i + 1
				}
				return first, last, nil
			}
			if depth != 0 {
				return 0, 0, formatError(sql, i, errFormatSyntax)
			}
			first, verb = -1, ""
			i++
			continue
		}
		raw, word, err := formatToken(rest, driver)
		if err != nil {
			return 0, 0, formatError(sql, i, err)
		}
		if word != "" {
			if first < 0 {
				first, verb = i, word
			}
			if compoundSQL(driver, verb, word) || word == "GO" || word == "DELIMITER" {
				return 0, 0, formatError(sql, i, errFormatSyntax)
			}
			switch word {
			case "(":
				depth++
			case ")":
				depth--
				if depth < 0 {
					return 0, 0, formatError(sql, i, errFormatSyntax)
				}
			}
			last = i + len(raw)
		}
		i += len(raw)
	}
}

// Comments after the terminator may be selected too. Never include them
// in the replacement or accept a second statement hidden among them.
func formatTrivia(sql, driver string) bool {
	for rest := strings.TrimLeft(sql, " \t\r\n"); rest != ""; {
		raw, word, err := formatToken(rest, driver)
		if err != nil || word != "" {
			return false
		}
		rest = strings.TrimLeft(rest[len(raw):], " \t\r\n")
	}
	return true
}
