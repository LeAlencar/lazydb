package db

import (
	"reflect"
	"testing"
)

// Reuse the isolated composite-key fixtures for every engine. Compare the
// unpaged stream with the same ordered browser query, including bound filters.
func checkTableRead(t *testing.T, b Backend, schema, table string, cols []ColumnInfo, filtered TableQuery) {
	t.Helper()
	for _, q := range []TableQuery{filtered, {Sort: filtered.Sort, Desc: true}} {
		want, err := q.Page(t.Context(), b, schema, table, cols, 20, 0)
		if err != nil {
			t.Fatal(err)
		}
		read, err := q.FullRead(b, schema, table, cols)
		if err != nil {
			t.Fatal(err)
		}
		var got [][]string
		err = read.Stream(t.Context(), func(batch *QueryResult) error {
			got = append(got, batch.Rows...)
			return nil
		})
		if err != nil || !reflect.DeepEqual(got, want.Rows) {
			t.Fatalf("full read lost the browser's order or filters: %v", err)
		}
	}
}

func TestFullReadUnavailable(t *testing.T) {
	for _, b := range []Backend{nil, &oracleBackend{schema: "SYS"}} {
		if _, err := (TableQuery{}).FullRead(b, "main", "orders", nil); err == nil {
			t.Fatal("unsupported read offered")
		}
	}
}
