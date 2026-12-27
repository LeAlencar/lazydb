package rowdata

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestFlatObjects(t *testing.T) {
	const a = `{"id":9007199254740993,"amount":1.200,"active":false,"city":"Belém"}`
	const b = `{"city":null,"active":true,"amount":-3e-9,"id":"002"}`
	for format, raw := range map[string]string{"json": "[" + a + "," + b + "]", "jsonl": "\ufeff" + a + "\n\n" + b + "\n"} {
		r, err := Read(t.Context(), strings.NewReader(raw), format)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(r.Columns, []string{"id", "amount", "active", "city"}) ||
			!reflect.DeepEqual(r.Rows, [][]string{{"9007199254740993", "1.200", "false", "Belém"}, {"002", "-3e-9", "true", ""}}) ||
			!r.IsNull(1, 3) || r.Numeric[0] || !r.Numeric[1] {
			t.Fatalf("%s: %+v", format, r)
		}
	}
}

func TestInvalidDataDoesNotEchoValues(t *testing.T) {
	for format, tests := range map[string][]string{
		"json": {`null`, `[]`, `[{}]`, `{"error":{"message":"private"}}`, `{"columns":["a"]}`,
			`{"rows":[],"columns":[]}`, `{"rows":[[1,2]],"columns":["x"]}`, `{"columns":["x"],"rows":[[1],[]]}`,
			`{"columns":["a"],"rows":[],"truncated":null}`, `{"columns":["a"],"rows":[],"row_count":1}`,
			`{"columns":["a"],"rows":[],"rows":[]}`, `{"columns":["a"],"rows":[],"private":42}`,
			`[{"x":"private"}] {}`, `[{"x":1,"x":2}]`, `[{"x":1},{"y":"private"}]`, `[{"x":1},{}]`,
			`[{"x":{"private":true}}]`, `[{"x":1}`, `[{"x":`, `[{"` + strings.Repeat("X", MaxLabelBytes+1) + `":1}]`, string([]byte{0xff})},
		"jsonl": {"\n", `{} {}`, `{"name":"private"} {}`, "{\"x\":12}\n[]"},
		"csv":   {"", "a,b\nprivate", "a\n\"private", strings.Repeat("a,", MaxColumns) + "b"},
	} {
		for _, raw := range tests {
			r, err := Read(t.Context(), strings.NewReader(raw), format)
			if err == nil || r != nil || strings.Contains(err.Error(), "private") {
				t.Fatalf("%s %q: %+v %v", format, raw, r, err)
			}
		}
	}
}

func TestLimits(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Read(ctx, strings.NewReader(""), "json"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, input := range []string{strings.Repeat("x", MaxBytes+1), strings.Repeat("x\n", MaxRows+2), strings.Repeat(strings.Repeat("a,", 99)+"z\n", MaxCells/100+2)} {
		if _, err := Read(t.Context(), strings.NewReader(input), "csv"); err == nil {
			t.Fatal("did not enforce input bounds")
		}
	}
}
