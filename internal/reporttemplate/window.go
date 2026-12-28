package reporttemplate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
)

const windowColumn = `([A-Za-z_][A-Za-z_0-9]*(?:\.[A-Za-z_][A-Za-z_0-9]*)?)`

var (
	windowStart = regexp.MustCompile(`(?i)^\s*SELECT\b`)
	windowLower = regexp.MustCompile(`(?i)\b(?:WHERE|AND)\s+` + windowColumn + `\s*>=\s*$`)
	windowUpper = regexp.MustCompile(`(?i)^\s*AND\s+` + windowColumn + `\s*<\s*$`)
	windowEnd   = regexp.MustCompile(`(?i)^\s*(?:$|;\s*$|(?:AND|ORDER\s+BY)\b)`)
	// Deliberately conservative, even inside comments or strings. A SQL
	// row cap can silently split a group of equal watermarks.
	windowUnsupported = regexp.MustCompile(`(?i)\b(?:OR|UNION|INTERSECT|EXCEPT|LIMIT|OFFSET|FETCH|TOP|ROWNUM)\b`)
	errWindow         = errors.New("use a SELECT with column >= {{lower:int}} AND column < {{upper:int}} on the same column, matching int, date or month bounds and no SQL row cap")
)

// Window holds the validated, typed inputs to one incremental export.
// The only value that needs to survive a run is the exclusive upper cursor.
type Window struct {
	*Template
	Kind, Upper, ParameterDigest string `json:"-"`
	args                         []any
	lower                        int
}

// Window checks actual marker positions, never marker-like text in comments
// or quoted strings. SQL semantics beyond the predicate still require review.
func (t *Template) Window(params []string, upper string) (*Window, error) {
	i := slices.Index(t.order, "lower")
	kind := t.byName["lower"].Type
	if i < 0 || i+1 >= len(t.order) || t.order[i+1] != "upper" ||
		kind != t.byName["upper"].Type || kind != "int" && kind != "date" && kind != "month" ||
		slices.Contains(t.order[:i], "upper") || slices.Contains(t.order[i+2:], "lower") || slices.Contains(t.order[i+2:], "upper") ||
		t.defaults["lower"] != nil || t.defaults["upper"] != nil {
		return nil, errWindow
	}
	left := windowLower.FindStringSubmatch(t.fragments[i])
	right := windowUpper.FindStringSubmatch(t.fragments[i+1])
	if left == nil || right == nil || left[1] != right[1] || !windowEnd.MatchString(t.fragments[i+2]) ||
		!windowStart.MatchString(t.fragments[0]) || windowUnsupported.MatchString(t.SQL("postgres")) {
		return nil, errWindow
	}
	// Use the upper bound as a temporary lower value so the normal binder
	// rejects missing, duplicate and unknown parameters before profile lookup.
	args, err := t.Args(append(slices.Clip(params), "lower="+upper, "upper="+upper))
	if err != nil {
		return nil, errors.New("check --upper and --param types with report describe, omit lower and upper from --param")
	}
	values := make(map[string]any)
	for j, name := range t.order {
		if j != i && j != i+1 {
			values[name] = args[j]
		}
	}
	// Sorted map keys and parsed values make flag order and equivalent
	// integer spellings immaterial. Never persist this encoding itself.
	data, err := json.Marshal(values)
	if err != nil {
		return nil, errWindow
	}
	sum := sha256.Sum256(data)
	return &Window{Template: t, Kind: kind, Upper: fmt.Sprint(args[i+1]), ParameterDigest: hex.EncodeToString(sum[:]), args: args, lower: i}, nil
}

func (w *Window) Args(lower string) ([]any, error) {
	value, ok := (Parameter{Type: w.Kind}).Parse(lower)
	if !ok {
		return nil, errors.New("supply a valid --lower for the first window or reset")
	}
	upper := w.args[w.lower+1]
	if w.Kind == "int" && value.(int64) >= upper.(int64) || w.Kind != "int" && lower >= w.Upper {
		return nil, errors.New("--upper must be greater than the lower bound or saved checkpoint")
	}
	args := slices.Clone(w.args)
	args[w.lower] = value
	return args, nil
}
