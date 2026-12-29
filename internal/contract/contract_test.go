package contract

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

const sample = `{"version":1,"min_rows":1,"max_rows":2,"columns":[
	{"label":"é","types":["integer","boolean"],"nullable":false},
	{"label":"é","types":["text"],"nullable":true}]}`

func TestContractDefinition(t *testing.T) {
	for _, edit := range [][2]string{
		{`"version":1`, `"version":3`}, {`"version":1,`, ""}, {`"version":1`, `"Version":1`},
		{`"version":1`, `"version":2,"version":1`}, {`"max_rows":2`, `"max_rows":null`},
		{`"min_rows":1`, `"min_rows":-1`}, {`"max_rows":2`, `"max_rows":0`}, {`"max_rows":2`, `"max_rows":2.5`},
		{`"min_rows":1`, `"private":1`}, {`"label":"é",`, ""}, {`"label"`, `"Label"`},
		{`"label":"é"`, `"label":"é","label":"private"`}, {`"label":"é"`, `"label":null`},
		{`"nullable":false`, `"nullable":null`}, {`,"nullable":false`, ""}, {`"nullable"`, `"private"`},
		{`["text"]`, `[]`}, {`["text"]`, `["text","text"]`}, {`["text"]`, `["private"]`},
		{`["text"]`, `[null]`}, {`["text"]`, `"text"`}, {"é", "\xff"},
	} {
		raw := strings.Replace(sample, edit[0], edit[1], 1)
		if _, err := parse([]byte(raw)); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("invalid or disclosing parse for %q: %v", raw, err)
		}
	}
	for _, raw := range []string{"", sample + "{}", `{"version":1,"columns":[]}`, `{"version":1,"columns":[null]}`} {
		if _, err := parse([]byte(raw)); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestContractLocalFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "private.json")
	if err := os.WriteFile(path, []byte(sample+strings.Repeat(" ", MaxBytes-len(sample))), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err != nil {
		t.Fatal(err)
	}
	link := path + ".link"
	if err := os.Symlink(path, link); err == nil {
		if _, err := Load(link); err == nil {
			t.Fatal("followed a symlink")
		}
	}
	if err := os.WriteFile(path, []byte(sample+strings.Repeat(" ", MaxBytes)), 0600); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", "-", dir, path, path + ".missing", "https://private.invalid"} {
		if _, err := Load(invalid); err == nil || strings.Contains(err.Error(), "private") {
			t.Error("accepted or echoed a nonlocal, unreadable or oversized contract")
		}
	}
}

func TestContractTypes(t *testing.T) {
	for _, tc := range []struct {
		typ       string
		good, bad []string
	}{
		{"text", []string{"", "NULL", "漢字", "1", " "}, []string{"\xff"}},
		{"integer", []string{"+001", "-0", strings.Repeat("9", 200)}, []string{"", " 1", "1.0", "1e5", "１２"}},
		{"number", []string{"-7", "+01.20", "1e-10", "0.10E+12345"}, []string{"", "1.", ".2", "2 ", "Inf", "NaN", "0x1", "1,2"}},
		{"boolean", []string{"true", "false"}, []string{"0", "TRUE", "1", "f", ""}},
		{"date", []string{"2024-02-29", "0000-01-01"}, []string{"2025-02-29", "2020-1-01", "2020-01-01T00:00:00Z", ""}},
		{"binary", nil, []string{"", "0xff"}},
	} {
		col := column{types: []string{tc.typ}}
		for _, value := range tc.good {
			if !col.accepts(value, false) {
				t.Errorf("%s rejected %q", tc.typ, value)
			}
		}
		for _, value := range tc.bad {
			if col.accepts(value, false) {
				t.Errorf("%s accepted %q", tc.typ, value)
			}
		}
		if col.accepts("1", true) != (tc.typ == "binary") {
			t.Errorf("binary treated as %s", tc.typ)
		}
	}
}

func TestContractPositions(t *testing.T) {
	c, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	header := []string{"é", "é"}
	good := &db.QueryResult{Columns: header, Rows: [][]string{{"true", ""}, {"007", ""}}, Nulls: [][]bool{nil, {false, true}}}
	if err := c.Check(ctx, good); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		data db.QueryResult
		want Violation
	}{
		{db.QueryResult{Columns: header}, Violation{"min_rows", 1, 0}},
		{db.QueryResult{Columns: []string{"é", "É"}}, Violation{"label", 2, 0}},
		{db.QueryResult{Columns: []string{"é"}}, Violation{"column_count", 2, 0}},
		{db.QueryResult{Columns: []string{"é", "é", "é"}}, Violation{"column_count", 3, 0}},
		{db.QueryResult{Columns: header, Rows: [][]string{{"1", ""}, {"", ""}}}, Violation{"type", 1, 2}},
		{db.QueryResult{Columns: header, Rows: [][]string{{"", ""}}, Nulls: [][]bool{{true, false}}}, Violation{"nullable", 1, 1}},
		{db.QueryResult{Columns: header, Rows: [][]string{{"1", ""}, {"2", ""}, {"3", ""}}}, Violation{"max_rows", 3, 0}},
	} {
		err := c.Check(ctx, &tc.data)
		if v, ok := errors.AsType[*Violation](err); !ok || *v != tc.want {
			t.Errorf("expected %+v, got %v", tc.want, err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if !errors.Is(c.Check(cancelled, good), context.Canceled) {
		t.Fatal("ignored cancellation")
	}
}
