package config

import (
	"fmt"
	"strings"
	"unicode"
)

// These keys are resolved only while browsing. Input fields, modals and the
// SQL editor keep their native shortcuts.
var browserKeys = map[string]string{
	"json":   "J",
	"editor": ":", "find": "/", "connect": "c", "theme": "t", "explorer": "b",
	"filters": "F", "preview": "V",
	"sort": "s", "filter": "f", "match": "=", "parent": "o", "pin": "P", "edit": "e",
	"children": "O",
}

func (c *Config) BrowserKeys() map[string]string {
	keys := make(map[string]string, len(browserKeys))
	for action, key := range browserKeys {
		if override, ok := c.Keybindings[action]; ok {
			key = override
		}
		keys[action] = key
	}
	return keys
}

func (c *Config) SelectedAppearance() Appearance {
	return c.AppearanceFor(c.AppearanceProfile)
}

func (c *Config) AppearanceFor(profile string) Appearance {
	if profile != "" {
		return c.AppearanceProfiles[profile]
	}
	return c.Appearance
}

func validName(s string) bool {
	return strings.TrimSpace(s) != "" && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (c *Config) ValidatePreferences() error {
	if err := c.ValidateClients(); err != nil {
		return err
	}
	if err := c.Appearance.Validate(); err != nil {
		return err
	}
	for name, a := range c.AppearanceProfiles {
		if !validName(name) {
			return fmt.Errorf("invalid appearance profile name")
		}
		if err := a.Validate(); err != nil {
			return fmt.Errorf("profile %q: %w", name, err)
		}
	}
	if _, ok := c.AppearanceProfiles[c.AppearanceProfile]; c.AppearanceProfile != "" && !ok {
		return fmt.Errorf("unknown appearance profile %q", c.AppearanceProfile)
	}
	for name, sql := range c.Snippets {
		if !validName(name) || strings.TrimSpace(sql) == "" || strings.ContainsRune(sql, 0) {
			return fmt.Errorf("invalid SQL snippet %q", name)
		}
	}
	for action, key := range c.Keybindings {
		if _, ok := browserKeys[action]; !ok {
			return fmt.Errorf("unknown browser command %q", action)
		}
		if len(key) != 1 || key[0] < '!' || key[0] > '~' || strings.Contains("hjklgGynprq?1234", key) {
			return fmt.Errorf("invalid or reserved browser key %q", key)
		}
	}
	used := map[string]string{}
	for action, key := range c.BrowserKeys() {
		if other, exists := used[key]; exists {
			return fmt.Errorf("browser key %q conflicts between %s and %s", key, other, action)
		}
		used[key] = action
	}
	return nil
}
