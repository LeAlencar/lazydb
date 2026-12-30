package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Path returns the config location without reading or creating it.
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "lazydb", "config.json"), nil
}

// LoadFromPath reads the config from the given path, returning an empty Config if the file doesn't exist.
func LoadFromPath(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &Config{ActiveConnIndex: -1}, nil
	}
	if err != nil {
		return nil, err
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// SaveToPath writes the config to the given path, creating parent directories if needed.
func SaveToPath(path string, cfg *Config) error {
	return saveToPath(path, cfg, nil)
}

func saveToPath(path string, cfg *Config, beforeReplace func() error) error {
	// Never persist a secret reference together with inline credentials.
	for _, c := range cfg.Connections {
		if c.Keyring != "" || c.HasSecretRef() || c.SSH != nil {
			if err := c.Validate(); err != nil {
				return err
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}

	// Replace atomically so an interrupted save cannot corrupt a working config.
	f, err := os.CreateTemp(filepath.Dir(path), ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if beforeReplace != nil {
		if err := beforeReplace(); err != nil {
			return err
		}
	}
	return os.Rename(f.Name(), path)
}

// Load reads the config from the default path (~/.config/lazydb/config.json).
func Load() (*Config, error) {
	path, err := Path()
	if err != nil {
		return nil, err
	}
	return LoadFromPath(path)
}

// Save writes the config to the default path (~/.config/lazydb/config.json).
func Save(cfg *Config) error {
	path, err := Path()
	if err != nil {
		return err
	}
	return SaveToPath(path, cfg)
}
