//go:build duckdb && cgo && (((linux || darwin) && (amd64 || arm64)) || (windows && amd64))

package errcode

import (
	"testing"

	"github.com/duckdb/duckdb-go/v2"
)

func TestDuckDBQueryDiagnostics(t *testing.T) {
	for typ, want := range map[duckdb.ErrorType]string{
		duckdb.ErrorTypeParser: "syntax", duckdb.ErrorTypePermission: "permission_denied",
		duckdb.ErrorTypeInterrupt: "cancelled", duckdb.ErrorTypeBinder: "unknown", duckdb.ErrorTypeCatalog: "unknown",
	} {
		d := Diagnose(&duckdb.Error{Type: typ, Msg: "ambiguous column\nLINE 1: private"}, "SELECT 1")
		if d.Category != want || d.Position != 0 || d.Code != Failed {
			t.Errorf("type %d: %v", typ, d.Fields())
		}
	}
}
