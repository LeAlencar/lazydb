package export

import (
	"slices"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestMaskReason(t *testing.T) {
	for want, names := range map[string][]string{
		"cpf":        {"CPF", "C.P.F.", "clienteCPF", " cpf_do_cliente ", "Número CPF", "nu_cpf", "cpf_cnpj"},
		"email":      {"EMAIL", "E-mail", "customerEmailAddress", "primary_e_mail", "endereço de e-mail", "email.pessoal", "workEmailAddr"},
		"phone":      {"phone_number", "userMobilePhone", "telephone", "cell-phone", "FONE", "telefoneComercial", "celular_2", "nu\u0301mero do telefone", "tel_cliente"},
		"annotation": {"note [PII]", "info [sensitive]", "contato [SENSÍVEL] ", "email [pii]"},
		"":           {"", "id", "name", "microphone", "microfone", "headphones", "telephone_book", "hotel", "telescópio", "profile", "email_verified", "email_address_count", "has_email", "email_status", "cpf_valido", "cpf_hash", "cpfStatus", "mobile_app", "phone_type", "pii", "note [pii] flag"},
	} {
		for _, name := range names {
			if got := MaskReason(name); got != want {
				t.Errorf("MaskReason(%q) = %q, want %q", name, got, want)
			}
		}
	}
}

func TestSuggestionReviewAndAcceptance(t *testing.T) {
	columns := []string{"id", "CPF", "cpf", "email", "phone", "note, extra [pii]", "status"}
	src := &db.QueryResult{
		Columns: columns,
		Rows:    [][]string{{"7", "a", "b", "", "c", "d", "e"}},
		Nulls:   [][]bool{{false, false, false, false, true}},
	}
	manual, err := ParseMask([]string{"email"})
	if err != nil {
		t.Fatal(err)
	}
	base := manual.WithRequired([]string{"status"})
	accepted := base.WithSuggestions()
	review, err := base.Review(columns)
	want := []MaskSuggestion{{1, "cpf"}, {2, "cpf"}, {4, "phone"}, {5, "annotation"}}
	if err != nil || !slices.Equal(review.Suggestions, want) || !slices.Equal(review.MaskedColumns, []int{3, 6}) {
		t.Fatal(review, err)
	}
	got, err := accepted.Apply(src)
	if err != nil || !got.IsNull(0, 4) || !slices.Equal(got.Rows[0], []string{"7", redacted, redacted, redacted, "", redacted, redacted}) {
		t.Fatal("accepted masks lost a position or NULL", err)
	}
	if src.Rows[0][1] != "a" || src.Rows[0][4] != "c" {
		t.Fatal("modified source")
	}
	if _, err := accepted.WithRequired([]string{"missing"}).Match(columns); err == nil {
		t.Fatal("suggestions bypassed a required label")
	}
	if _, err := base.Review(columns[:5]); err == nil {
		t.Fatal("review ignored a missing required label")
	}
}
