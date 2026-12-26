package db

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Open selects a driver from the URL. PostgreSQL also accepts legacy libpq DSNs.
// Neither routing nor parsing errors should echo passwords to the terminal.
func Open(ctx context.Context, dsn string, readOnly bool) (Backend, error) {
	if dsn == DemoDSN {
		return openDemo(ctx)
	}
	scheme, _, found := strings.Cut(dsn, ":")
	switch strings.ToLower(scheme) {
	case "oracle":
		return openOracle(ctx, dsn, readOnly)
	case "sqlite":
		return openSQLite(ctx, dsn, readOnly)
	case "mysql", "mariadb":
		return openMySQL(ctx, dsn, readOnly)
	case "sqlserver":
		return openSQLServer(ctx, dsn, readOnly)
	case "postgres", "postgresql":
	default:
		if (found && !strings.Contains(scheme, "=")) || !strings.Contains(dsn, "=") {
			return nil, errors.New("unsupported connection string, see lazydb drivers")
		}
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("invalid PostgreSQL connection string")
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &postgresBackend{pool, readOnly}, nil
}

type postgresBackend struct {
	*pgxpool.Pool
	readOnly bool
}

func (p *postgresBackend) Driver() string        { return "postgres" }
func (p *postgresBackend) Database() string      { return p.Config().ConnConfig.Database }
func (p *postgresBackend) Host() string          { return p.Config().ConnConfig.Host }
func (p *postgresBackend) DefaultSchema() string { return "public" }
