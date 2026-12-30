package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPaneLayoutsPersistenceOptIn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"remember_layouts":true,"session":{"enabled":true}}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFromPath(path)
	if err != nil || cfg.RememberPanes {
		t.Fatal("legacy preferences enabled pane storage", err)
	}
	cfg.RememberPanes = true
	if err := SaveToPath(path, cfg); err != nil {
		t.Fatal(err)
	}
	if saved, err := LoadFromPath(path); err != nil || !saved.RememberPanes || !saved.RememberLayouts || !saved.Session.Enabled {
		t.Fatal("independent preference did not round trip", err)
	}
}
