package queryeditor

import (
	"strings"
	"testing"
)

func TestClickHouseStatementBoundaries(t *testing.T) {
	const first = "SELECT 'a\\';b', `x\\`;y` FROM t;"
	query, err := statementAt(first+" SELECT 2", 12, "clickhouse")
	if err != nil || query != first {
		t.Fatalf("wrong statement: %q, %v", query, err)
	}
	formatted, err := formatSQL(query, "clickhouse")
	if err != nil || !strings.Contains(formatted, "'a\\';b', `x\\`;y`") {
		t.Fatalf("quoted content changed: %q, %v", formatted, err)
	}
}
