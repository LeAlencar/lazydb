package config

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAppearance(t *testing.T) {
	for _, a := range []Appearance{{}, {Theme: "auto"}, {Theme: "dark"}, {Theme: "light", SidebarWidth: 80}, {Theme: "terminal", SidebarWidth: 16, Colors: map[string]string{"accent": "#abCDEF", "bar": "0", "sidebar": "255"}}} {
		if err := a.Validate(); err != nil {
			t.Fatalf("%+v %v", a, err)
		}
	}
	for _, a := range []Appearance{{Theme: "bad"}, {SidebarWidth: 15}, {SidebarWidth: 81}, {Colors: map[string]string{"accent": "#12"}}, {Colors: map[string]string{"accent": "256"}}, {Colors: map[string]string{"bar": "\x1b[m"}}, {Colors: map[string]string{"bogus": "17"}}} {
		if err := a.Validate(); err == nil {
			t.Errorf("accepted %+v", a)
		}
	}
}

func TestAppearanceSurvivesProfileSave(t *testing.T) {
	out, err := json.Marshal(Config{})
	if err != nil || strings.Contains(string(out), "appearance") {
		t.Fatal("changed legacy format")
	}
	var cfg Config
	if err := json.Unmarshal([]byte(`{"appearance":{"theme":"terminal","bold":false,"italic":true,"mouse":false,"icons":false,"related_preview":false,"sidebar_width":22,"reduced_motion":true,"colors":{"accent":"42"}}}`), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.AddConnection(Connection{Name: "sample", Env: "DEMO_DSN"})
	path := filepath.Join(t.TempDir(), "config.json")
	if err := SaveToPath(path, &cfg); err != nil {
		t.Fatal(err)
	}
	got, err := LoadFromPath(path)
	if err != nil || !reflect.DeepEqual(got, &cfg) || got.Appearance.Bold == nil || *got.Appearance.Bold {
		t.Fatalf("lost preferences: %+v %v", got, err)
	}
}
