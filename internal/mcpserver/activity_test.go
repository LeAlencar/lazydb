package mcpserver

import (
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/activity"
)

func TestActivityDiscovery(t *testing.T) {
	isolatedDiscovery(t)
	cfg := discoveryDatabases(t)
	t.Setenv(activity.Environment, "1")
	parent, finish, err := activity.Start(t.Context(), "", false, true)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer finish()
		s, _ := discoverySession(t, parent, discoveryGrants)
		call(t, s, "list_connections", args{}, false)
		call(t, s, "tables", args{"connection": "catalog"}, false)
		call(t, s, "query", args{"connection": "private_value", "sql": "SELECT 'private_value'"}, true)
		call(t, s, "private_tool", args{"connection": "sales"}, true)
	}()
	view, err := activity.Read()
	if err != nil || len(view.Recent) != 4 || len(view.Running) != 0 || view.Sessions != 0 {
		t.Fatal(view, err)
	}
	expected := map[string]string{
		"list_connections": "discovery ok",
		"tables":           activity.Profile(cfg.Connections[0].Name) + " ok",
		"query":            "discovery denied",
		"unknown":          activity.Profile(cfg.Connections[1].Name) + " denied",
	}
	for _, r := range view.Recent {
		if r.Target+" "+r.Status != expected[r.Tool] || strings.Contains(r.Task, "private") {
			t.Fatal("incorrect discovery metadata", r)
		}
		delete(expected, r.Tool)
	}
}
