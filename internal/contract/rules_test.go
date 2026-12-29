package contract

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func parseRuleContract(t *testing.T, raw string) *Contract {
	t.Helper()
	c, err := parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func wantRuleFailure(t *testing.T, err error, want Violation) {
	t.Helper()
	if v, ok := errors.AsType[*Violation](err); !ok || *v != want || strings.Contains(err.Error(), "private") {
		t.Fatalf("want %+v, got %v", want, err)
	}
}

const ruleContract = `{"version":2,"columns":[
	{"label":"private","types":["integer","number"],"nullable":false,"min":"-0.01","max":9007199254740993.01},
	{"label":"private","types":["number"],"nullable":true,"allowed":["-0","9007199254740993.01"]},
	{"label":"status","types":["text"],"nullable":true,"allowed":["","paid"]}],
	"comparisons":[{"left":1,"op":"<=","right":2}],"unique":[[3,1]]}`

func TestContractRuleDefinitions(t *testing.T) {
	for _, edit := range [][2]string{
		{`"version":2`, `"version":1`}, {`"min"`, `"Min"`}, {`"min"`, `"min":0,"min"`},
		{`"-0.01"`, `"9007199254740993.01001"`}, {`"-0.01"`, `null`}, {`"-0.01"`, `"NaN"`},
		{`"max":9007199254740993.01`, `"max":true`}, {`"min":"-0.01"`, `"min":{}`},
		{`["","paid"]`, `[]`}, {`["","paid"]`, `null`}, {`["","paid"]`, `[null]`},
		{`["","paid"]`, `["",""]`}, {`["","paid"]`, `[1]`}, {`["","paid"]`, `["a"],"allowed":["b"]`},
		{`"9007199254740993.01"`, `"+0.00e5"`}, {`"9007199254740993.01"`, `"private"`},
		{`"integer","number"`, `"text"`}, {`"text"`, `"binary"`}, {`"text"`, `"text","integer"`},
		{`"left":1`, `"left":0`}, {`"right":2`, `"right":4`}, {`"right":2`, `"right":3`},
		{`"right":2`, `"right":1`}, {`"right":2`, `"right":null`}, {`"right":2`, `"Right":2`},
		{`"op":"<="`, `"op":"private"`}, {`"op":"<="`, `"op":"=","op":"<"`},
		{`"op":"<=",`, ""}, {`"left":1`, `"private":1,"left":1`},
		{`{"left":1,"op":"<=","right":2}`, ""}, {`{"left":1,"op":"<=","right":2}`, `null`},
		{`[[3,1]]`, `[]`}, {`[[3,1]]`, `[[]]`}, {`[[3,1]]`, `[null]`}, {`[[3,1]]`, `[[null]]`},
		{`[[3,1]]`, `[[0]]`}, {`[[3,1]]`, `[[4]]`}, {`[[3,1]]`, `[[1,1]]`}, {`[[3,1]]`, `[[1,2],[2,1]]`},
	} {
		raw := strings.Replace(ruleContract, edit[0], edit[1], 1)
		if _, err := parse([]byte(raw)); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("accepted or echoed invalid rule %s: %v", edit[1], err)
		}
	}
	for _, extra := range []string{`"unique":[[2]],`, `"comparisons":[{"left":1,"op":"=","right":2}],`} {
		if _, err := parse([]byte(strings.Replace(sample, `"columns"`, extra+`"columns"`, 1))); err == nil {
			t.Fatal("version 1 accepted version 2 rules")
		}
	}
	if _, err := parse([]byte(strings.Replace(sample, `"types":["text"]`, `"types":["text"],"allowed":["x"]`, 1))); err == nil {
		t.Fatal("version 1 accepted allowed")
	}
}

func TestContractDecimalOrder(t *testing.T) {
	// Ordered equivalence classes, including exponents beyond machine integers.
	groups := [][]string{
		{"-1e100000000000000000000"}, {"-100.01"}, {"-1E+2", "-100.00"},
		{"-0.1", "-1e-1"}, {"-1e-100000000000000000000"}, {"-0", "+000", "0.00E+900"},
		{"1e-100000000000000000000"}, {"0.0000100", "+01e-5"}, {"1"}, {"1.00000000000000001"},
		{"9007199254740992"}, {"9007199254740993", "90071992547409930e-1"},
		{strings.Repeat("9", 2000)}, {"1e100000000000000000000", "10e99999999999999999999"},
	}
	for i, group := range groups {
		for _, a := range group {
			for j, others := range groups {
				for _, b := range others {
					x, y := parseDecimal(a), parseDecimal(b)
					if (x.compare(y) < 0) != (i < j) || (x.compare(y) == 0) != (i == j) || (x.key() == y.key()) != (i == j) {
						t.Fatalf("incorrect decimal order or equality in groups %d and %d", i, j)
					}
				}
			}
		}
	}
}

func TestContractTypeOnlyNumbersRemainUnbounded(t *testing.T) {
	data := &db.QueryResult{Columns: []string{"é", "é"}, Rows: [][]string{{strings.Repeat("9", MaxNumberBytes+1), ""}}}
	for _, spec := range []string{sample, strings.Replace(sample, `"version":1`, `"version":2`, 1)} {
		if err := parseRuleContract(t, spec).Check(t.Context(), data); err != nil {
			t.Fatal(err)
		}
	}
}

func TestContractRulesAcrossBatches(t *testing.T) {
	c := parseRuleContract(t, ruleContract)
	header := []string{"private", "private", "status"}
	ctx := t.Context()
	data := &db.QueryResult{Columns: header}
	if err := c.Check(ctx, data); err != nil {
		t.Fatal("empty result", err)
	}
	data.Rows = [][]string{
		{"-0.0100", "0", ""}, {"900719925474099301E-2", "9007199254740993.0100", "paid"},
		{"10", "", ""}, {"10", "", ""}, {"10", "", "paid"},
	}
	data.Nulls = [][]bool{nil, nil, {false, true, true}, {false, true, true}, {false, true, false}}
	v := c.Validator()
	if err := v.CheckBatch(ctx, data); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := c.Validator().CheckBatch(cancelled, data); !errors.Is(err, context.Canceled) {
		t.Fatal("missing cancellation", err)
	}
	repeat := &db.QueryResult{Columns: header, Rows: [][]string{{"+001.0e1", "9007199254740993.01", "paid"}}}
	wantRuleFailure(t, v.CheckBatch(ctx, repeat), Violation{"unique", 3, 6})
	if err := c.Check(ctx, repeat); err != nil {
		t.Fatal("shared keys across exports", err)
	}
	for _, tc := range []struct {
		row  []string
		want Violation
	}{
		{[]string{"-0.01001", "0", "paid"}, Violation{"range", 1, 1}},
		{[]string{"9007199254740993.010001", "0", "paid"}, Violation{"range", 1, 1}},
		{[]string{"0", "9007199254740993.011", "paid"}, Violation{"allowed", 2, 1}},
		{[]string{"0", "0", "Paid"}, Violation{"allowed", 3, 1}},
		{[]string{"1e-1000000", "0", "paid"}, Violation{"comparison", 1, 1}},
		{[]string{strings.Repeat("0", MaxNumberBytes+1), "0", "paid"}, Violation{"number_limit", 1, 1}},
	} {
		wantRuleFailure(t, c.Check(ctx, &db.QueryResult{Columns: header, Rows: [][]string{tc.row}}), tc.want)
	}
}

func TestContractUniqueBudget(t *testing.T) {
	const spec = `{"version":2,"columns":[{"label":"x","types":["text"],"nullable":false},
		{"label":"x","types":["text"],"nullable":false}],"unique":[[1,2],[2]]}`
	c := parseRuleContract(t, spec)
	data := &db.QueryResult{Columns: []string{"x", "x"}, Rows: [][]string{{"a\x00", "b"}, {"a", "\x00b"}, {"", ""}}}
	if err := c.Check(t.Context(), data); err != nil {
		t.Fatal("ambiguous key encoding", err)
	}
	data.Rows = append(data.Rows, []string{"different", "b"})
	wantRuleFailure(t, c.Check(t.Context(), data), Violation{"unique", 2, 4})

	// The two rules share one budget. The tuple needs four bytes including
	// its two length prefixes, leaving no room for the second key.
	data.Rows = [][]string{{"a", "b"}}
	for _, budget := range []string{"count", "bytes"} {
		v := c.Validator()
		if budget == "count" {
			v.keys.count = MaxUniqueKeys - 1
		} else {
			v.keys.bytes = MaxUniqueBytes - 4
		}
		wantRuleFailure(t, v.CheckBatch(t.Context(), data), Violation{"unique_limit", 2, 1})
	}
}

func TestContractComparisonOperators(t *testing.T) {
	const spec = `{"version":2,"columns":[{"label":"d","types":["date"],"nullable":false},
		{"label":"d","types":["date"],"nullable":false}],"comparisons":[{"left":2,"op":"OP","right":1}]}`
	for op, pass := range map[string][3]bool{
		"=": {false, true, false}, "!=": {true, false, true},
		"<": {true, false, false}, "<=": {true, true, false},
		">": {false, false, true}, ">=": {false, true, true},
	} {
		c := parseRuleContract(t, strings.Replace(spec, "OP", op, 1))
		for i, day := range []string{"2024-02-28", "2024-02-29", "2024-03-01"} {
			data := &db.QueryResult{Columns: []string{"d", "d"}, Rows: [][]string{{"2024-02-29", day}}}
			err := c.Check(t.Context(), data)
			if pass[i] {
				if err != nil {
					t.Fatal(op, i, err)
				}
			} else {
				wantRuleFailure(t, err, Violation{"comparison", 2, 1})
			}
		}
	}
}
