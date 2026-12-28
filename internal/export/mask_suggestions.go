package export

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Match the whole name. Qualifiers can occur on either side, as in
// customerEmail or telefone_do_cliente. A substring such as "phone" in
// "microphone" or a status field like email_verified is insufficient.
func columnPattern(names string) *regexp.Regexp {
	const qualifier = `(?:customer|client|cliente|user|usuario|person|pessoa|contact|contato|employee|funcionario|` +
		`billing|shipping|cobranca|entrega|home|work|office|business|residencial|comercial|corporativo|` +
		`personal|pessoal|particular|primary|principal|secondary|secundario|alternate|alternativo|main|` +
		`number|numero|num|nr|nu|do|da|de|[0-9]+)*`
	return regexp.MustCompile(`^` + qualifier + `(?:` + names + `)` + qualifier + `$`)
}

var (
	cpfColumn   = columnPattern("cpf|cpfcnpj|cnpjcpf")
	emailColumn = columnPattern("email|emailaddress|emailaddr|enderecoemail|enderecodeemail")
	phoneColumn = columnPattern("phone|telephone|mobile|mobilephone|cellphone|telefone|celular|fone|tel")
)

// MaskReason returns a fixed reason code or "" for no suggestion. It accepts
// only the output label. Keep it independent of row data and driver types.
func MaskReason(label string) string {
	name := norm.NFC.String(strings.ToLower(strings.TrimSpace(label)))
	if strings.HasSuffix(name, "[pii]") || strings.HasSuffix(name, "[sensitive]") || strings.HasSuffix(name, "[sensível]") {
		return "annotation"
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.Is(unicode.Mn, r) || strings.ContainsRune("_.-", r) {
			return -1
		}
		return r
	}, norm.NFD.String(name))
	switch {
	case cpfColumn.MatchString(name):
		return "cpf"
	case emailColumn.MatchString(name):
		return "email"
	case phoneColumn.MatchString(name):
		return "phone"
	default:
		return ""
	}
}

// WithSuggestions opts in for this invocation. Resolve against the actual
// result columns alongside the mandatory and manually selected labels.
func (m Mask) WithSuggestions() Mask {
	m.suggested = true
	return m
}

// MaskReview uses the same zero-based indexes as the receipt. SQL expressions
// can become labels, so even the review omits raw names and mask selectors.
type MaskReview struct {
	MaskedColumns []int            `json:"masked_columns"`
	Suggestions   []MaskSuggestion `json:"suggestions"`
}

type MaskSuggestion struct {
	Index  int    `json:"index"`
	Reason string `json:"reason"`
}

func (m Mask) Review(columns []string) (MaskReview, error) {
	hide, err := m.Match(columns)
	if err != nil {
		return MaskReview{}, err
	}
	review := MaskReview{MaskedColumns: []int{}, Suggestions: []MaskSuggestion{}}
	for i, label := range columns {
		if hide[i] {
			review.MaskedColumns = append(review.MaskedColumns, i)
		} else if reason := MaskReason(label); reason != "" {
			review.Suggestions = append(review.Suggestions, MaskSuggestion{Index: i, Reason: reason})
		}
	}
	return review, nil
}
