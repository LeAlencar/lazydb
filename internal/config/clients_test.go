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
		{Name: "North", Profiles: []string{"live"}, Queries: []ClientResource{ref}, Reports: []ClientResource{ref}},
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
	} {
		var c Client
		if err := json.Unmarshal([]byte(raw), &c); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("accepted or printed inline settings", err)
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
