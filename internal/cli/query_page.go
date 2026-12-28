package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

func (p printer) queryPage(ctx context.Context, pool db.Backend, sql string, o options, ssh *sshtunnel.Config) error {
	if pool.Driver() == "clickhouse" {
		return db.ErrClickHousePaging
	}
	key, err := pageKey()
	if err != nil {
		return errors.New("cannot access private query-page.key in the lazydb config directory")
	}
	scope := []string{o.name, o.dsn}
	if ssh != nil {
		scope = append(scope, ssh.User, ssh.Address(), ssh.KnownHosts)
	}
	pager, err := db.NewQueryPager(pool, key, scope...)
	if err != nil {
		return err
	}
	r, next, err := pager.Read(ctx, sql, o.limit, o.pageToken)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	p.audit.Result(len(r.Rows), r.Truncated)
	return export.WritePageJSON(p.out, r, next)
}

// Publish the complete random key once, even when two CLI processes start
// paging together. A link cannot overwrite a concurrent winner or a symlink.
func pageKey() ([]byte, error) {
	path, err := config.Path()
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	path = filepath.Join(dir, "query-page.key")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		f, createErr := os.CreateTemp(dir, ".query-page-*")
		if createErr != nil {
			return nil, createErr
		}
		defer os.Remove(f.Name())
		key := make([]byte, 32)
		rand.Read(key)
		_, writeErr := f.Write(key)
		if err := errors.Join(writeErr, f.Close()); err != nil {
			return nil, err
		}
		if err := os.Link(f.Name(), path); err == nil {
			return key, nil
		} else if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != 32 || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("expected a private page key")
	}
	return os.ReadFile(path)
}
