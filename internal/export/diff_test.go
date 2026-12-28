package export

import (
	"slices"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/rowdata"
)

func TestRedactDiff(t *testing.T) {
	a := &db.QueryResult{Columns: []string{"id", "Label", "label"}, Rows: [][]string{{"7", "a", "b"}}}
	b := &db.QueryResult{Columns: []string{"id", "Label", "label"}, Rows: [][]string{{"7", "", "b"}}, Nulls: [][]bool{{false, true, false}}}
	d, err := rowdata.Compare(t.Context(), a, b, []string{"id"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	bad, _ := ParseMask([]string{"label,missing"})
	if _, err = bad.RedactDiff(d); err == nil || *d.Changed[0].Before[1] != "a" {
		t.Fatal("did not validate the entire mask before applying it")
	}
	mask, _ := ParseMask([]string{" label "})
	columns, err := mask.RedactDiff(d)
	if err != nil || !slices.Equal(columns, []int{1, 2}) {
		t.Fatal(columns, err)
	}
	c := d.Changed[0]
	if !slices.Equal(c.Columns, []int{1}) || *c.Before[0] != "7" || *c.Before[1] != redacted ||
		*c.Before[2] != redacted || c.After[1] != nil || *c.After[2] != redacted ||
		a.Rows[0][1] != "a" || b.Rows[0][2] != "b" {
		t.Fatal("changed source data, original differences or NULLs, or missed a masked label")
	}
}
