package config

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestClientsRoundTrip(t *testing.T) {
	ref := ClientResource{Name: "common", Label: "Orders"}
	cfg := &Config{ActiveConnIndex: -1, Clients: []Client{
		{Name: "North", Profiles: []string{"live"}, Aliases: ClientAliases{"prod": "live"}, Queries: []ClientResource{ref}, Reports: []ClientResource{ref}, ReportTheme: "north.json"},
		{Name: "South", Profiles: []string{"Live"}, Queries: []ClientResource{ref}, Reports: []ClientResource{ref}},
		{Name: "Empty", Profiles: []string{}},
	}}
	if err := cfg.ValidatePreferences(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := SaveToPath(path, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := LoadFromPath(path)
	if err != nil || !reflect.DeepEqual(got, cfg) || got.ClientForProfile("live") != "North" || got.ClientForProfile("Live") != "South" || got.ClientForProfile("LIVE") != "" {
		t.Fatalf("client definitions changed: %+v, %v", got, err)
	}
}

func TestClientsRejectAmbiguousAndInlineDefinitions(t *testing.T) {
	client := Client{Name: "North", Profiles: []string{"live"}}
	for _, bad := range []Client{
		{Name: "North", Profiles: []string{"stage"}},
		{Name: "South", Profiles: []string{"live"}},
		{Name: "South", Profiles: []string{"stage", "stage"}},
		{Name: "South", Profiles: []string{""}},
		{Name: " South", Profiles: []string{"stage"}},
		{Name: "bad\x1b", Profiles: []string{"stage"}},
		{Name: "South", Profiles: []string{"postgres://secret@host/db"}},
		{Name: "South", Profiles: []string{"stage"}, Queries: []ClientResource{{Name: "one"}, {Name: "two", Label: "one"}}},
		{Name: "South", Profiles: []string{"stage"}, Reports: []ClientResource{{Name: "one"}, {Name: "one", Label: "two"}}},
	} {
		cfg := Config{Clients: []Client{client, bad}}
		if err := cfg.ValidatePreferences(); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("accepted or exposed invalid definition: %+v", bad)
		}
	}
	for _, raw := range []string{
		`{"name":"A","profiles":["a"],"dsn":"secret"}`,
		`{"name":"A","profiles":[{"password":"secret"}]}`,
		`{"name":"A","profiles":["a"],"queries":[{"name":"q","sql":"secret"}]}`,
		`{"name":"A","profiles":["a"],"aliases":{"prod":{"dsn":"secret"}}}`,
		`{"name":"A","profiles":["a"],"aliases":{"prod":"a","pr\u006fd":"secret"}}`,
		`{"name":"A","profiles":["a"],"aliases":{},"Aliases":{"prod":"secret"}}`,
		`{"name":"A","profiles":["a"],"aliases":null}`,
		`{"name":"A","profiles":["a"],"aliases":{"prod":null}}`,
		`{"name":"A","profiles":["a"],"report_theme":null}`,
		`{"name":"A","profiles":["a"],"report_theme":"../secret.json"}`,
		`{"name":"A","profiles":["a"],"report_theme":"https://secret/x.json"}`,
		`{"name":"A","profiles":["a"],"report_theme":"x.json","Report_Theme":"secret.json"}`,
	} {
		var c Client
		if err := json.Unmarshal([]byte(raw), &c); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("accepted or printed inline settings", err)
		}
	}
}

func TestResolveClientAlias(t *testing.T) {
	cfg := Config{
		Connections: []Connection{{Name: "db/north", Env: "NORTH"}, {Name: "south", Env: "SOUTH"}, {Name: "north/legacy", Env: "OLD"}},
		Clients: []Client{
			{Name: "north", Profiles: []string{"db/north"}, Aliases: ClientAliases{"prod": "db/north"}},
			{Name: "team/east", Profiles: []string{"south"}, Aliases: ClientAliases{"prod": "south"}},
		},
	}
	for name, want := range map[string]int{"north/prod": 0, "team/east/prod": 1, "db/north": 0, "north/legacy": 2} {
		if i, err := cfg.ResolveConnection(name); err != nil || i != want {
			t.Errorf("resolve %q: %d, %v", name, i, err)
		}
	}
	if _, err := cfg.Find("north/prod"); err == nil || cfg.ClientForProfile("north/prod") != "" {
		t.Fatal("alias became a saved identity")
	}
	for _, name := range []string{"prod", "North/prod", "north/Prod", "north/db/north", "north/south", "north/", "/prod"} {
		if _, err := cfg.ResolveConnection(name); err == nil {
			t.Errorf("guessed %q", name)
		}
	}
	for _, aliases := range []ClientAliases{
		{"prod": "south"}, {"prod": "team/east/prod"}, {"prod": "missing"}, {"prod": "postgres://secret@host/db"},
		{"legacy": "db/north"}, {"": "db/north"}, {"a/b": "db/north"}, {" prod": "db/north"},
		{"password=secret": "db/north"}, {"\x1b": "db/north"}, {"..": "db/north"},
	} {
		cfg.Clients[0].Aliases = aliases
		if err := cfg.ValidateClients(); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("accepted or exposed invalid aliases: %v", err)
		}
		for alias := range aliases {
			if _, err := cfg.ResolveConnection("north/" + alias); err == nil {
				t.Errorf("resolved invalid alias %q", alias)
			}
		}
	}
}

func TestAddClientValidatesOnlyNewReferences(t *testing.T) {
	cfg := &Config{
		Connections: []Connection{{Name: "dev", Env: "DEV_URL"}},
		Clients:     []Client{{Name: "Old", Profiles: []string{"removed"}}},
	}
	if err := cfg.AddClient("New", []string{"dev", "missing"}); err == nil || len(cfg.Clients) != 1 || cfg.ClientForProfile("dev") != "" {
		t.Fatal("failed creation changed ownership")
	}
	profiles := []string{"dev"}
	if err := cfg.AddClient("New", profiles); err != nil {
		t.Fatal(err)
	}
	profiles[0] = "removed"
	if cfg.ClientForProfile("dev") != "New" || cfg.ClientForProfile("removed") != "Old" {
		t.Fatal("ownership changed after validation")
	}
}
