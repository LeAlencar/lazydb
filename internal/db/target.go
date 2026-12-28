package db

import (
	"crypto/sha256"
	"encoding/json"
	"path/filepath"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TargetFingerprint binds authenticated local state to a connection. Use
// only as associated data. Neither the digest nor the inputs are public.
func TargetFingerprint(b Backend, domain string, scope ...string) ([sha256.Size]byte, error) {
	target := []string{domain, b.Driver(), b.Host(), b.Database(), b.DefaultSchema()}
	switch pool := b.(type) {
	case *duckdbBackend:
		target = append(target, pool.path)
	case *sqliteBackend:
		// Database() exposes only the basename. Resolve relative paths and links.
		if filepath.IsAbs(pool.path) {
			path, err := filepath.EvalSymlinks(pool.path)
			if err != nil {
				return [sha256.Size]byte{}, err
			}
			target = append(target, path)
		}
	case interface{ Config() *pgxpool.Config }:
		// A libpq DSN can omit values supplied by the environment.
		c := pool.Config().ConnConfig
		target = append(target, c.User, strconv.Itoa(int(c.Port)))
	}
	data, err := json.Marshal(append(target, scope...))
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	return sha256.Sum256(data), nil
}
