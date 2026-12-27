package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRememberLayoutsPreferenceMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	const legacy = `{"session":{"enabled":true,"drafts":true},"history":true,"keybindings":{"pin":"!"},"connections":[{"name":"local","env":"DB_URL"}]}`
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFromPath(path)
	if err != nil || cfg.RememberLayouts || cfg.ValidatePreferences() != nil {
		t.Fatal("legacy preferences opted in to table layouts", err)
	}
	cfg.RememberLayouts = true
	if err := SaveToPath(path, cfg); err != nil {
		t.Fatal(err)
	}
	if next, err := LoadFromPath(path); err != nil || !reflect.DeepEqual(next, cfg) {
		t.Fatal("layout preference disturbed other settings", err)
	}
}
