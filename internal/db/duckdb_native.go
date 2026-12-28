//go:build duckdb && cgo && (((linux || darwin) && (amd64 || arm64)) || (windows && amd64))

package db

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	_ "github.com/duckdb/duckdb-go/v2"
	"github.com/lealencar/lazydb/internal/errcode"
)

const DuckDBAvailable = true

// The driver parses options as a URL but passes the raw path before '?' to
// DuckDB. Never let a path component hide, introduce or change our options.
func duckdbPath(dsn string) (string, error) {
	invalid := errcode.InvalidProfile.New("expected duckdb:PATH to an existing local DuckDB file without URL options")
	_, encoded, _ := strings.Cut(dsn, ":")
	if strings.HasPrefix(encoded, "///") {
		encoded = encoded[2:]
	}
	path, err := url.PathUnescape(encoded)
	if err != nil || path == "" || !utf8.ValidString(path) || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "\x00\r\n?#\\") {
		return "", invalid
	}
	if strings.HasPrefix(path, "/") && filepath.VolumeName(path[1:]) != "" {
		path = path[1:]
	}
	if strings.Contains(strings.TrimPrefix(path, filepath.VolumeName(path)), ":") {
		return "", invalid
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return "", invalid
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil || strings.HasPrefix(filepath.ToSlash(path), "//") || strings.ContainsAny(path, "?#\x00\r\n") {
		return "", invalid
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", invalid
	}
	return path, nil
}

// Even the TUI opens read-only. Apply the startup restrictions before DuckDB
// sees the file, then disable further local file opens and lock settings.
const duckdbOptions = "?access_mode=read_only&enable_external_access=false" +
	"&autoinstall_known_extensions=false&autoload_known_extensions=false" +
	"&allow_community_extensions=false&allow_persistent_secrets=false" +
	"&max_temp_directory_size=0B&threads=2"

func openDuckDB(ctx context.Context, dsn string) (Backend, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := duckdbPath(dsn)
	if err != nil {
		return nil, err
	}
	pool, err := sql.Open("duckdb", filepath.ToSlash(path)+duckdbOptions)
	if err != nil {
		return nil, errcode.ConnectionFailed.New("cannot open DuckDB file read-only, check the format and close any writer")
	}
	pool.SetMaxOpenConns(1)
	// duckdb-go shares the database instance (and its global settings)
	// between tabs. The lock cannot be set again on an existing instance.
	var locked bool
	err = pool.QueryRowContext(ctx, "SELECT current_setting('lock_configuration')").Scan(&locked)
	if err == nil && !locked {
		_, err = pool.ExecContext(ctx, "SET disabled_filesystems = 'LocalFileSystem'; SET lock_configuration = true")
	}
	if err != nil {
		pool.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errcode.ConnectionFailed.New("could not restrict DuckDB file access")
	}
	return &duckdbBackend{db: pool, path: path}, nil
}
