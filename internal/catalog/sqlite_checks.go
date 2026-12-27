package catalog

import (
	"fmt"
	"regexp"
	"strings"
)

// SQLite has no CHECK pragma. Find CHECK clauses at table-body depth, ignoring
// quoted identifiers, strings, comments and nested expressions. Never evaluate
// any part of the stored declaration.
var sqliteToken = regexp.MustCompile("(?s)--[^\\n]*|/\\*.*?\\*/|'(?:''|[^'])*'|\"(?:\"\"|[^\"])*\"|`(?:``|[^`])*`|\\[[^]]*\\]|[\\pL_\\pN$]+|[^\\s]")

func (s *Schema) sqliteChecks(object, declaration string) {
	var prev, prior, name string
	depth, start, ordinal := 0, -1, 0
	for _, span := range sqliteToken.FindAllStringIndex(declaration, -1) {
		tok := declaration[span[0]:span[1]]
		if strings.HasPrefix(tok, "--") || strings.HasPrefix(tok, "/*") {
			continue
		}
		switch {
		case depth == 1 && strings.EqualFold(tok, "CHECK"):
			name = fmt.Sprintf("check_%d", ordinal)
			ordinal++
			if strings.EqualFold(prior, "CONSTRAINT") {
				name = prev
				switch name[0] {
				case '[':
					name = name[1 : len(name)-1]
				case '"', '\'', '`':
					quote := name[:1]
					name = strings.ReplaceAll(name[1:len(name)-1], quote+quote, quote)
				}
			}
		case tok == "(":
			if depth == 1 && strings.EqualFold(prev, "CHECK") {
				start = span[1]
			}
			depth++
		case tok == ")":
			depth--
			if depth == 1 && start >= 0 {
				key := Item{object, "check", name}
				if s.items[key] != nil {
					s.unavailable(object, "check", "unsupported", "Duplicate CHECK names. Only the table definition can be compared.")
					return
				}
				s.items[key] = Properties{"expression": declaration[start:span[0]]}
				start = -1
			}
		}
		prior, prev = prev, tok
	}
}
