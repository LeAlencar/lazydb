package rowdata

import (
	"strings"
	"testing"
)

func TestQueryBudgetInput(t *testing.T) {
	const meta = `"budget":200,"estimated_tokens":130,"limited_by":"bytes"`
	const base = `{"columns":["x"],"rows":[],"row_count":0,"truncated":true,` + meta + "}"
	in, err := ReadInput(t.Context(), strings.NewReader(base), "json")
	if err != nil || !in.TruncationKnown || !in.Truncated {
		t.Fatal(in, err)
	}
	for _, bad := range []string{
		strings.Replace(base, "true", "false", 1),
		strings.Replace(base, "bytes", "none", 1),
		strings.Replace(base, "bytes", "private_value", 1),
		strings.Replace(base, "130", "201", 1),
		strings.Replace(base, meta, `"budget":200`, 1),
		strings.Replace(base, "200", "null", 1),
		strings.Replace(base, meta, meta+","+meta, 1),
	} {
		if _, err := ReadInput(t.Context(), strings.NewReader(bad), "json"); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("unsafe or accepted inconsistent budget metadata", err)
		}
	}
}
