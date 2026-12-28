package db

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	clickHouseWord             = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*`)
	clickHouseEscapeIdentifier = strings.NewReplacer(`\`, `\\`, "`", "\\`")
)

// Quoted names and SQL strings both interpret backslash escapes.
func clickHouseQuote(name string) string {
	return "`" + clickHouseEscapeIdentifier.Replace(name) + "`"
}

// This is a conservative input check, not an authorization boundary.
// The HTTP request also requires readonly=1, and the server must restrict
// access to external sources, functions and data.
func clickHouseSelect(s string) bool {
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return false
	}
	s = strings.TrimPrefix(s, "\ufeff")
	started, ended := false, false
	for len(s) > 0 {
		switch {
		case strings.ContainsRune(" \r\n\t\f", rune(s[0])):
			s = s[1:]
			continue
		case strings.HasPrefix(s, "--"):
			_, s, _ = strings.Cut(s, "\n")
			continue
		case strings.HasPrefix(s, "/*"):
			comment, rest, ok := strings.Cut(s[2:], "*/")
			if !ok || strings.Contains(comment, "/*") {
				return false
			}
			s = rest
			continue
		}
		if ended {
			return false
		}
		word := clickHouseWord.FindString(s)
		if !started && !strings.EqualFold(word, "SELECT") {
			return false
		}
		started = true
		if word != "" {
			switch strings.ToUpper(word) {
			case "INTO", "OUTFILE", "FORMAT", "TOTALS", "SETTINGS", "UPDATE", "SHARE", "LOCK", "INSERT", "DELETE":
				return false
			}
			s = s[len(word):]
			continue
		}
		ch := s[0]
		s = s[1:]
		switch ch {
		case ';':
			ended = true
		case '$', '#': // no heredocs or alternate comment syntax
			return false
		case '\'', '"', '`':
			for {
				if len(s) == 0 {
					return false
				}
				c := s[0]
				s = s[1:]
				if c == ch {
					// A doubled delimiter starts another quoted span.
					break
				}
				if c == '\\' && len(s) > 0 {
					s = s[1:]
				}
			}
		}
	}
	return started
}
