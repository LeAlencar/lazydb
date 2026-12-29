package cli

import (
	"context"
	"errors"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/privatefile"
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
	pager, err := db.NewQueryPager(pool, key, o.targetScope(ssh)...)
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

func (o options) targetScope(ssh *sshtunnel.Config) []string {
	scope := []string{o.name, o.dsn}
	if ssh != nil {
		scope = append(scope, ssh.User, ssh.Address(), ssh.KnownHosts)
	}
	return scope
}

func pageKey() ([]byte, error) {
	return privatefile.Key("query-page.key", true)
}
