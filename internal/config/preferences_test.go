package config

import "testing"

func TestPreferences(t *testing.T) {
	c := Config{Keybindings: map[string]string{"sort": "f", "filter": "s"}, AppearanceProfile: "office", AppearanceProfiles: map[string]Appearance{"office": {Theme: "terminal"}}}
	if err := c.ValidatePreferences(); err != nil || c.SelectedAppearance().Theme != "terminal" || c.BrowserKeys()["sort"] != "f" {
		t.Fatal(err)
	}
	for _, bad := range []Config{
		{Keybindings: map[string]string{"sort": "P"}},
		{Keybindings: map[string]string{"sort": "q"}},
		{Keybindings: map[string]string{"fake": "a"}},
		{AppearanceProfile: "missing"},
		{AppearanceProfiles: map[string]Appearance{"test": {Theme: "unknown"}}},
		{Snippets: map[string]string{"empty": "  "}},
		{Snippets: map[string]string{"\x1bunsafe": "select 1"}},
	} {
		if err := bad.ValidatePreferences(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
