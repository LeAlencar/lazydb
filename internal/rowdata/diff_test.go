package rowdata

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func diffInput(t *testing.T, raw string) *db.QueryResult {
	t.Helper()
	r, err := Read(t.Context(), strings.NewReader(raw), "json")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestCompareCompositeKeys(t *testing.T) {
	before := diffInput(t, `{"columns":["a","b","v","n"],"rows":[
		["x\u0000","y","one",1.200],["x","\u0000y","two",2],
		[null,"k","three",3],["","k","four",4],["NULL","k","five",5]]}`)
	after := diffInput(t, `{"columns":["v","n","b","a"],"rows":[
		["four",4,"k",""],["two",2,"\u0000y","x"],["five",5,"k","NULL"],
		["one",1.2,"y","x\u0000"],["THREE",null,"k",null]]}`)
	d, err := Compare(t.Context(), before, after, []string{"b", "a"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if d.Truncated || d.UnchangedCount != 3 || len(d.Changed) != 2 || d.RowCount != 2 {
		t.Fatalf("%+v", d)
	}
	first, second := d.Changed[0], d.Changed[1]
	if !reflect.DeepEqual(first.Columns, []int{3}) || *first.Before[3] != "1.200" || *first.After[3] != "1.2" ||
		!reflect.DeepEqual(second.Columns, []int{2, 3}) || second.After[0] != nil || *second.After[2] != "THREE" || second.After[3] != nil {
		t.Fatalf("misaligned differences: %+v", d.Changed)
	}
	if after.Columns[0] != "v" || after.Rows[0][0] != "four" {
		t.Fatal("comparison mutated the input")
	}
}

func TestComparePartialResults(t *testing.T) {
	before := diffInput(t, `[{"id":1,"v":1},{"id":2,"v":2}]`)
	after := diffInput(t, `[{"id":3,"v":3},{"id":1,"v":null}]`)
	for _, before.Truncated = range []bool{false, true} {
		for _, after.Truncated = range []bool{false, true} {
			d, err := Compare(t.Context(), before, after, []string{"id"}, 3)
			if err != nil {
				t.Fatal(err)
			}
			if d.Truncated != (before.Truncated || after.Truncated) || d.BeforeTruncated != before.Truncated || d.AfterTruncated != after.Truncated ||
				d.OutputTruncated || d.RowCount != 3 || d.TotalRows != 3 || len(d.Changed) != 1 ||
				len(d.Removed)+len(d.UnmatchedBefore) != 1 || (len(d.UnmatchedBefore) == 1) != after.Truncated ||
				len(d.Inserted)+len(d.UnmatchedAfter) != 1 || (len(d.UnmatchedAfter) == 1) != before.Truncated {
				t.Fatalf("incorrect classification: %+v", d)
			}
			short, err := Compare(t.Context(), before, after, []string{"id"}, 1)
			if err != nil || !short.Truncated || !short.OutputTruncated || short.RowCount != 1 || short.TotalRows != 3 ||
				len(short.Changed) != 1 || len(short.Inserted)+len(short.Removed)+len(short.UnmatchedBefore)+len(short.UnmatchedAfter) != 0 {
				t.Fatalf("incorrect limit: %+v, %v", short, err)
			}
		}
	}
}

func TestCompareRejectsAmbiguousSnapshots(t *testing.T) {
	base := diffInput(t, `[{"id":1,"v":true}]`)
	for _, tc := range []struct {
		input string
		keys  []string
		want  string
	}{
		{`[{"id":2,"v":true}]`, nil, "--key"},
		{`[{"id":2,"v":true}]`, []string{""}, "nonempty"},
		{`[{"id":2,"v":true}]`, []string{"id", "id"}, "distinct"},
		{`[{"id":2,"v":true}]`, []string{"ID"}, "key column"},
		{`[{"id":2,"V":true}]`, []string{"id"}, "missing column"},
		{`[{"id":2,"v":true,"extra":3}]`, []string{"id"}, "extra columns"},
		{`{"columns":["id","v","v"],"rows":[]}`, []string{"id"}, "duplicate column"},
		{`[{"id":1,"v":"private"},{"id":null,"v":3},{"id":null,"v":4}]`, []string{"id"}, "after: duplicate key at rows 2 and 3"},
	} {
		result, err := Compare(t.Context(), base, diffInput(t, tc.input), tc.keys, 1)
		if result != nil || err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") {
			t.Errorf("want %q, got %+v, %v", tc.want, result, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Compare(ctx, base, base, []string{"id"}, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled comparison: %v", err)
	}
}
