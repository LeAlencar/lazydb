package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestQueryPagesOverStdio(t *testing.T) {
	b := demo(t)
	s, _ := connect(t, b, time.Second)
	const sql = "SELECT status, id FROM orders ORDER BY status, id"
	data := call(t, s, "query", args{"sql": sql, "limit": 2, "page": true}, false)
	var first queryResult
	if json.Unmarshal([]byte(data), &first) != nil || first.RowCount != 2 || !first.Truncated || first.NextPageToken == "" {
		t.Fatal("invalid first page")
	}
	cont := args{"sql": sql, "page_token": first.NextPageToken}
	last := call(t, s, "query", cont, false)
	if last != `{"columns":["status","id"],"row_count":5,"rows":[["paid","104"],["paid","106"],["pending","105"],["shipped","103"],["shipped","107"]],"truncated":false}` {
		t.Fatal("invalid continuation or extra token")
	}
	for _, in := range []args{
		{"sql": sql, "page_token": "private_value"}, {"sql": sql, "page_token": ""},
		{"sql": sql, "page_token": strings.Repeat("x", 129)}, {"sql": sql + " DESC", "page_token": first.NextPageToken},
		{"sql": sql, "page": true, "limit": 201}, {"sql": "SELECT * FROM orders ORDER BY status", "page": true},
		{"sql": "SELECT * FROM private_value ORDER BY id", "page": true},
		{"sql": "SELECT * FROM orders ORDER BY id; DELETE FROM orders", "page": true},
	} {
		if msg := call(t, s, "query", in, true); strings.Contains(msg, first.NextPageToken) {
			t.Fatal("tool error exposed continuation")
		}
	}
	// Even another session backed by the same database must start afresh.
	other, _ := connect(t, b, time.Second)
	call(t, other, "query", cont, true)
}
