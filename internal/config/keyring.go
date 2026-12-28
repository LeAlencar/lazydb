package config

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/zalando/go-keyring"
)

const keyringService = "lazydb"

var (
	keyringRef       = regexp.MustCompile(`^dsn-[0-9a-f]{32}$`)
	ErrInvalidDSN    = errors.New("expected a single database URL, see lazydb drivers")
	ErrNotMigratable = errors.New("migration requires a valid inline server profile")
	errMissingSecret = errors.New("keyring entry missing, remove and recreate this profile")
	errKeyring       = errors.New("cannot access OS keyring, check that it is available and unlocked")
	errInvalidSecret = errors.New("invalid or mismatched lazydb keyring entry")
)

// ResolveDSN retrieves the secret only when a profile is selected. Do not
// propagate provider errors, which can contain credentials or raw commands.
func (c Connection) ResolveDSN() (string, error) {
	return c.ResolveDSNContext(context.Background())
}

// ResolveDSNContext keeps the caller's deadline during profile resolution.
// OS keyring reads cannot be interrupted, so discard a late result.
func (c Connection) ResolveDSNContext(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if c.Keyring != "" || c.HasSecretRef() || c.SSH != nil {
		if err := c.Validate(); err != nil {
			return "", err
		}
	}
	if c.SecretRef != "" {
		return c.SecretRef.Resolve(ctx)
	}
	if c.HasSecretRef() {
		return c.OPFields.Resolve(ctx, c.Engine().Port)
	}
	if c.Keyring == "" {
		return c.DSN(), nil
	}
	value, err := keyring.Get(keyringService, c.Keyring)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if errors.Is(err, keyring.ErrNotFound) {
		return "", errMissingSecret
	}
	if err != nil {
		return "", errKeyring
	}
	dsn, ok := strings.CutPrefix(value, c.secretPrefix())
	if !ok || !validDSN(dsn) {
		return "", errInvalidSecret
	}
	return dsn, nil
}

// Bind the entry to the profile name inside the secret. A copied reference
// must not let a different profile connect to or delete this entry.
func (c Connection) secretPrefix() string { return "lazydb/v1 " + c.Name + "\n" }

// Check the shape offline. The driver validates engine-specific options on use.
func validDSN(dsn string) bool {
	if !utf8.ValidString(dsn) || strings.ContainsAny(dsn, "\x00\r\n") {
		return false
	}
	u, err := url.Parse(dsn)
	if err != nil || u.Fragment != "" {
		return false
	}
	switch u.Scheme {
	case "sqlite":
		return u.User == nil && u.RawQuery == "" && (u.Path != "" || u.Opaque != "")
	case "postgres", "postgresql":
		return u.Hostname() != "" || u.Path != "" || u.RawQuery != ""
	case "mysql", "mariadb", "clickhouse", "sqlserver", "oracle", "cockroachdb":
		return u.Hostname() != ""
	}
	return false
}

// AddKeyring saves a new profile without ever copying a DSN into Config.
func (cfg *Config) AddKeyring(name string, production bool, dsn string) error {
	return cfg.AddKeyringProfile(Connection{Name: name, Production: production}, dsn)
}

// AddKeyringProfile stores only public profile settings alongside the reference.
func (cfg *Config) AddKeyringProfile(profile Connection, dsn string) error {
	for _, c := range cfg.Connections {
		if c.Name == profile.Name {
			return errors.New("connection already exists")
		}
	}
	return cfg.saveKeyring(len(cfg.Connections), profile, dsn)
}

// MigrateKeyring replaces only a legacy server profile, in place.
func (cfg *Config) MigrateKeyring(index int) error {
	if index < 0 || index >= len(cfg.Connections) {
		return errors.New("invalid connection index")
	}
	c := cfg.Connections[index]
	if c.Keyring != "" || c.HasSecretRef() || c.Env != "" || c.Driver == "sqlite" || c.Validate() != nil {
		return ErrNotMigratable
	}
	return cfg.saveKeyring(index, Connection{
		Name: c.Name, Production: c.Production, SSH: c.SSH, ReportMasks: c.ReportMasks,
	}, c.DSN())
}

func (cfg *Config) saveKeyring(index int, c Connection, dsn string) error {
	if !validDSN(dsn) || c.SSH != nil && strings.HasPrefix(strings.ToLower(dsn), "sqlite:") {
		return ErrInvalidDSN
	}
	var id [16]byte
	rand.Read(id[:])
	c.Keyring = "dsn-" + hex.EncodeToString(id[:])
	if err := c.Validate(); err != nil {
		return err
	}
	next := *cfg
	next.Connections = slices.Clone(cfg.Connections)
	if index == len(next.Connections) {
		next.AddConnection(c)
	} else {
		next.Connections[index] = c
	}

	if err := keyring.Set(keyringService, c.Keyring, c.secretPrefix()+dsn); err != nil {
		if errors.Is(err, keyring.ErrSetDataTooBig) {
			return errors.New("database URL too long for the OS keyring")
		}
		return errKeyring
	}

	// Verify the value before replacing the only copy of legacy credentials.
	got, err := c.ResolveDSN()
	if err != nil || got != dsn {
		err = errors.New("could not verify saved keyring entry")
	} else {
		err = Save(&next)
	}
	if err != nil {
		if !deleteSecret(c.Keyring) {
			return errors.New("profile save failed and a new lazydb keyring entry may remain")
		}
		return err
	}
	*cfg = next
	return nil
}

// A dismissed Secret Service prompt can produce a successful Delete call
// without actually removing the item. Require confirmation from the store.
func deleteSecret(ref string) bool {
	err := keyring.Delete(keyringService, ref)
	if err == nil {
		_, err = keyring.Get(keyringService, ref)
	}
	return errors.Is(err, keyring.ErrNotFound)
}

// DeleteProfile removes only a verified entry. Save the config first so a
// failed file replacement can never destroy a working profile's credentials.
func (cfg *Config) DeleteProfile(index int) error {
	return cfg.deleteProfile(index, deleteSecret)
}

func (cfg *Config) deleteProfile(index int, remove func(string) bool) error {
	if index < 0 || index >= len(cfg.Connections) {
		return errors.New("invalid connection index")
	}
	c := cfg.Connections[index]
	removeSecret := false
	if c.Keyring != "" {
		for i, other := range cfg.Connections {
			if i != index && other.Keyring == c.Keyring {
				return errors.New("cannot delete a shared keyring entry")
			}
		}
		_, err := c.ResolveDSN()
		if err != nil && !errors.Is(err, errMissingSecret) {
			return err
		}
		removeSecret = err == nil
	}

	next := *cfg
	next.Connections = slices.Clone(cfg.Connections)
	next.RemoveConnection(index)
	if err := Save(&next); err != nil {
		return err
	}
	if removeSecret && !remove(c.Keyring) {
		if restore := Save(cfg); restore != nil {
			*cfg = next
			return errors.New("profile removed but keyring cleanup and config restore failed")
		}
		return errors.New("could not confirm keyring entry deletion, profile retained")
	}
	*cfg = next
	return nil
}
