package reporttemplate

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
)

type Parameter struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
}

// Only discovery metadata is public. Each gap between fragments corresponds
// to one driver argument, even when a parameter occurs multiple times.
type Template struct {
	Name       string      `json:"name"`
	Parameters []Parameter `json:"parameters"`
	sourceHash [sha256.Size]byte
	fragments  []string
	order      []string
	byName     map[string]Parameter
	defaults   map[string]any
}

var (
	marker    = regexp.MustCompile(`^\{\{([A-Za-z_][A-Za-z0-9_]{0,63}):(text|int|bool|date|month)\}\}`)
	errMarker = errors.New("expected {{name:type}} with type text, int, bool, date or month")
)

// SourceHash identifies the exact reviewed bytes, including repeated marker
// names that would be lost in the driver SQL. It is never part of discovery.
func (t *Template) SourceHash() string { return fmt.Sprintf("%x", t.sourceHash) }

// Parse validates a template in memory without reading a file or selecting a target.
func Parse(name, sql string) (*Template, error) {
	sourceHash := sha256.Sum256([]byte(sql))
	sql = strings.TrimPrefix(sql, "\ufeff")
	if !utf8.ValidString(sql) || strings.ContainsRune(sql, 0) || strings.TrimSpace(sql) == "" {
		return nil, errors.New("expected non-empty UTF-8 report SQL without NUL bytes")
	}
	t := &Template{sourceHash: sourceHash, Name: name, Parameters: []Parameter{}, byName: make(map[string]Parameter)}
	start := 0
	for i := 0; i < len(sql); {
		s := sql[i:]
		switch {
		case strings.HasPrefix(s, "--"):
			_, rest, _ := strings.Cut(s, "\n")
			i = len(sql) - len(rest)
		case strings.HasPrefix(s, "/*"):
			comment, rest, ok := strings.Cut(s[2:], "*/")
			if !ok || strings.Contains(comment, "/*") {
				return nil, errors.New("unterminated or nested report SQL comment")
			}
			i = len(sql) - len(rest)
		case strings.ContainsRune("'\"`[", rune(s[0])):
			// A doubled delimiter closes one span and opens the next.
			end := s[0]
			if end == '[' {
				end = ']'
			}
			n := strings.IndexByte(s[1:], end)
			if n < 0 {
				return nil, errors.New("unterminated report SQL quote")
			}
			i += n + 2
		case strings.HasPrefix(s, "{{"):
			match := marker.FindStringSubmatch(s)
			if match == nil {
				return nil, errMarker
			}
			p := Parameter{Name: match[1], Type: match[2], Required: true}
			if prior, exists := t.byName[p.Name]; !exists {
				t.Parameters = append(t.Parameters, p)
				t.byName[p.Name] = p
			} else if prior.Type != p.Type {
				return nil, errors.New("conflicting types for repeated report parameter")
			}
			t.fragments = append(t.fragments, sql[start:i])
			t.order = append(t.order, p.Name)
			i += len(match[0])
			start = i
		case strings.HasPrefix(s, "::"): // PostgreSQL cast
			i += 2
		case strings.ContainsRune("{}?:@$", rune(s[0])):
			// Mixing native placeholders can shift positional bindings.
			return nil, errMarker
		default:
			i++
		}
	}
	t.fragments = append(t.fragments, sql[start:])
	return t, nil
}

// SameDefinition also checks marker order. Different repeated parameters
// can produce identical driver SQL and identical discovery metadata.
func (t *Template) SameDefinition(other *Template) bool {
	return other != nil && t.Name == other.Name && slices.Equal(t.Parameters, other.Parameters) &&
		slices.Equal(t.fragments, other.fragments) && slices.Equal(t.order, other.order)
}

// Source shows the reviewed SQL with typed markers, before choosing a driver.
// Never interpolate bound inputs into this text.
func (t *Template) Source() string {
	var b strings.Builder
	b.WriteString(t.fragments[0])
	for i, name := range t.order {
		fmt.Fprintf(&b, "{{%s:%s}}", name, t.byName[name].Type)
		b.WriteString(t.fragments[i+1])
	}
	return b.String()
}

// SQL never receives parameter values. Only the driver's bind syntax varies.
func (t *Template) SQL(driver string) string {
	var b strings.Builder
	for i, fragment := range t.fragments {
		if i > 0 {
			b.WriteString(db.BindMarker(driver, i))
		}
		b.WriteString(fragment)
	}
	return b.String()
}

// Args validates the entire command before resolving the database target.
// Never return parser errors that include the original input.
func (t *Template) Args(params []string) ([]any, error) {
	values := make(map[string]any)
	for _, param := range params {
		name, value, ok := strings.Cut(param, "=")
		if !ok || name == "" {
			return nil, errors.New("expected --param NAME=VALUE")
		}
		p, known := t.byName[name]
		if !known {
			return nil, errors.New("unknown --param name, see report describe")
		}
		if _, exists := values[name]; exists {
			return nil, errors.New("duplicate --param name")
		}
		v, ok := p.Parse(value)
		if !ok {
			return nil, fmt.Errorf("invalid %s value for --param %s", p.Type, p.Name)
		}
		values[p.Name] = v
	}
	for _, p := range t.Parameters {
		if _, ok := values[p.Name]; !ok {
			value, found := t.defaults[p.Name]
			if !found {
				return nil, fmt.Errorf("missing --param %s (%s)", p.Name, p.Type)
			}
			values[p.Name] = value
		}
	}
	args := make([]any, len(t.order))
	for i, name := range t.order {
		args[i] = values[name]
	}
	return args, nil
}

// Parse checks a single value using the same rules as Args.
func (p Parameter) Parse(s string) (any, bool) {
	switch p.Type {
	case "text":
		return s, utf8.ValidString(s) && !strings.ContainsRune(s, 0)
	case "int":
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil
	case "bool":
		return s == "true", s == "true" || s == "false"
	case "month", "date":
		layout := time.DateOnly
		if p.Type == "month" {
			layout = "2006-01"
		}
		_, err := time.Parse(layout, s)
		return s, err == nil
	}
	return nil, false
}
