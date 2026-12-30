package reporttemplate

import (
	"strings"
	"testing"
)

func TestDeclaredRequirements(t *testing.T) {
	const entry = "[[require]]\nschema='main'\ntable='A.b'\ncolumn='Código'\n"
	got, err := parseRequirements(entry + "type='DECIMAL(10,2)'\n" + strings.Replace(entry, "Código", "código", 1))
	if err != nil || len(got) != 2 || got[0] != (Requirement{"main", "A.b", "Código", "DECIMAL(10,2)"}) || got[1].Type != "" {
		t.Fatal(got, err)
	}
	for _, raw := range []string{
		"", entry + entry, entry + "column='other'", entry + "Column='other'", entry + "type=''", entry + "type=1", entry + "extra='private'",
		strings.Replace(entry, "schema=", "Schema=", 1), strings.Replace(entry, "'Código'", `"col\nname"`, 1),
		"[[require]]\nschema='main'\ntable='x'", entry + "[[private]]", "invalid private",
	} {
		if _, err := parseRequirements(raw); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("expected a safe validation error", raw, err)
		}
	}
}
