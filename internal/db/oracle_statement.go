package db

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

var oracleWord = regexp.MustCompile(`^[a-zA-Z0-9_$#]+`)
var errOracleSelect = errors.New("expected one read-only Oracle SELECT statement")

// Oracle SQL sent over the wire has no trailing semicolon. Recognize a single
// terminator outside literals and comments, including Oracle's q'[...]' syntax.
// The CLI excludes WITH (which can declare PL/SQL functions), locking reads,
// and sequence increments, in addition to using a read-only transaction.
func oracleStatement(statement string, readOnly bool) (string, string, error) {
	if !utf8.ValidString(statement) || strings.ContainsRune(statement, 0) {
		return "", "", errors.New("Oracle SQL must be valid UTF-8 without NUL bytes")
	}
	var verb string
	s := strings.TrimSpace(statement)
	ended := false
	for len(s) > 0 {
		switch {
		case strings.HasPrefix(s, "--"):
			_, s, _ = strings.Cut(s, "\n")
			continue
		case strings.HasPrefix(s, "/*"):
			end := strings.Index(s[2:], "*/")
			if end < 0 {
				return "", "", errors.New("unterminated Oracle comment")
			}
			s = s[end+4:]
			continue
		case strings.ContainsRune(" \t\r\n\f", rune(s[0])):
			s = s[1:]
			continue
		}
		if ended {
			return "", "", errors.New("only one Oracle statement is allowed")
		}
		word := strings.ToUpper(oracleWord.FindString(s))
		if verb == "" {
			if readOnly && word != "SELECT" {
				return "", "", errOracleSelect
			}
			if word == "" {
				return "", "", errors.New("expected an Oracle statement")
			}
			verb, statement = word, s
			// PL/SQL blocks require their final semicolon and may contain
			// multiple nested statements. Only the interactive editor reaches here.
			if verb == "BEGIN" || verb == "DECLARE" {
				return s, verb, nil
			}
		}
		if readOnly && (word == "UPDATE" || word == "INTO" || word == "NEXTVAL") {
			return "", "", errOracleSelect
		}
		s = s[len(word):]
		switch {
		case (word == "Q" || word == "NQ") && len(s) >= 2 && s[0] == '\'':
			delim, width := utf8.DecodeRuneInString(s[1:])
			if i := strings.IndexRune("[({<", delim); i >= 0 {
				delim = rune("])}>"[i])
			}
			_, rest, found := strings.Cut(s[1+width:], string(delim)+"'")
			if !found {
				return "", "", errors.New("unterminated Oracle quoted literal")
			}
			s = rest
		case word != "":
			continue
		case s[0] == '\'' || s[0] == '"':
			// A doubled quote closes one span and starts the next.
			end := strings.IndexByte(s[1:], s[0])
			if end < 0 {
				return "", "", errors.New("unterminated Oracle quote")
			}
			s = s[end+2:]
		case s[0] == ';':
			statement = statement[:len(statement)-len(s)]
			ended = true
			s = s[1:]
		default:
			s = s[1:]
		}
	}
	if verb == "" {
		return "", "", errors.New("expected an Oracle statement")
	}
	return statement, verb, nil
}
