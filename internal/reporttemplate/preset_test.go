package reporttemplate

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestPresetDefaults(t *testing.T) {
	report, err := Parse("sales", "SELECT {{note:text}}, {{n:int}}, {{ok:bool}}, {{note:text}}, {{when:date}}, {{month:month}}, {{other:text}}")
	if err != nil {
		t.Fatal(err)
	}
	for key, bad := range map[string][]any{
		"note": {true, "\x00", 1.2}, "n": {"1", true}, "ok": {"false", int64(1)},
		"when": {"2026-02-29", int64(1)}, "month": {"2026-13"}, "unknown": {"private"},
	} {
		for _, value := range bad {
			if err := report.setDefaults(map[string]any{key: value}); err == nil || strings.Contains(err.Error(), "private") {
				t.Fatalf("accepted bad default for %s or leaked its value", key)
			}
		}
	}
	const note = "private='東京', {{n:int}}"
	if err := report.setDefaults(map[string]any{"note": note, "n": int64(0), "ok": false, "when": "2024-02-29", "month": "2026-12"}); err != nil {
		t.Fatal(err)
	}
	if data, err := json.Marshal(report); err != nil || strings.Contains(string(data), "private") || strings.Contains(string(data), "2026-12") {
		t.Fatal("template metadata exposed a default")
	}
	for _, params := range [][]string{nil, {"other=x", "n=oops"}, {"other=x", "n=1", "n=2"}, {"other=x", "more=1"}} {
		if _, err := report.Args(params); err == nil {
			t.Fatal("accepted invalid overrides")
		}
	}
	args, err := report.Args([]string{"other=", "note=replaced", "n=-7"})
	if err != nil || !slices.Equal(args, []any{"replaced", int64(-7), false, "replaced", "2024-02-29", "2026-12", ""}) {
		t.Fatal(args, err)
	}
	args, err = report.Args([]string{"other=x"})
	if err != nil || !slices.Equal(args, []any{note, int64(0), false, note, "2024-02-29", "2026-12", "x"}) {
		t.Fatal(args, err)
	}
}
