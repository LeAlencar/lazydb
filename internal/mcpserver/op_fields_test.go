//go:build !windows

package mcpserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/secretref"
)

func TestOPFieldsDiscovery(t *testing.T) {
	isolatedDiscovery(t)
	dir, err := filepath.Abs("../secretref/testdata")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "calls")
	const item = "op://work/private_value"
	t.Setenv("PATH", dir)
	t.Setenv("LAZYDB_FAKE_LOG", log)
	t.Setenv("LAZYDB_FAKE_REF", item)
	t.Setenv("LAZYDB_FAKE_MODE", "")
	t.Setenv("LAZYDB_FAKE_PASSWORD", "")
	cfg := &config.Config{Connections: []config.Connection{{
		Name: "private_value", OPFields: secretref.OPFields{
			Item: item, Driver: "mysql", HostField: "host", DatabaseField: "database",
			UsernameField: "username", PasswordField: "password",
		},
	}}}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	const policy = "[[connections]]\nname='public'\nprofile='private_value'\nmode='catalog'\ntools=['ping']\n"
	s, _ := discoverySession(t, t.Context(), policy)
	list := call(t, s, "list_connections", args{}, false)
	call(t, s, "ping", args{"connection": "other"}, true)
	if _, err := os.Stat(log); !os.IsNotExist(err) || strings.Contains(list, "private") || strings.Contains(list, "op://") {
		t.Fatal("discovery contacted provider or disclosed private data")
	}
	for range 2 {
		msg := call(t, s, "ping", args{"connection": "public"}, true)
		if strings.Contains(msg, "private") || strings.Contains(msg, "do_not_emit") {
			t.Fatal("failed lookup exposed provider output")
		}
	}
	if calls, err := os.ReadFile(log); err != nil || strings.Count(string(calls), "read --no-newline "+item+"/password\n") != 2 {
		t.Fatal("missing password did not trigger fresh lookup")
	}
}
