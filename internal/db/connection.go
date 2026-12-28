package db

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

// Open selects a driver from the URL. PostgreSQL also accepts legacy libpq DSNs.
// Neither routing nor parsing errors should echo passwords to the terminal.
func Open(ctx context.Context, dsn string, readOnly bool) (Backend, error) {
	return open(ctx, dsn, readOnly, nil)
}

// OpenWithSSH keeps the driver and its TLS settings intact. The setup
// context expires independently of the pool (e.g. after MCP startup).
func OpenWithSSH(ctx context.Context, dsn string, readOnly bool, cfg *sshtunnel.Config) (Backend, error) {
	if cfg == nil {
		return Open(ctx, dsn, readOnly)
	}
	scheme, _, _ := strings.Cut(dsn, ":")
	if dsn == DemoDSN || strings.EqualFold(scheme, "sqlite") || strings.EqualFold(scheme, "duckdb") {
		return nil, errcode.InvalidProfile.New("SSH requires a network database")
	}
	tunnel, err := sshtunnel.Open(ctx, *cfg)
	if ctx.Err() != nil {
		tunnel.Close()
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, tunnel.Close)
	b, err := open(ctx, dsn, readOnly, tunnel)
	if !stop() || ctx.Err() != nil {
		tunnel.Close()
		if b != nil {
			b.Close()
		}
		return nil, ctx.Err()
	}
	if err != nil {
		tunnel.Close()
		// Driver and remote errors can include credentials or server text.
		return nil, errcode.Classify(err, errcode.ConnectionFailed).New("cannot open database over SSH, check the TCP target, TLS and forwarding permissions")
	}
	return b, nil
}

func open(ctx context.Context, dsn string, readOnly bool, tunnel *sshtunnel.Tunnel) (Backend, error) {
	if dsn == DemoDSN {
		return openDemo(ctx)
	}
	scheme, _, found := strings.Cut(dsn, ":")
	switch strings.ToLower(scheme) {
	case "clickhouse":
		return openClickHouse(ctx, dsn, tunnel)
	case "oracle":
		return openOracle(ctx, dsn, readOnly, tunnel)
	case "sqlite":
		return openSQLite(ctx, dsn, readOnly)
	case "duckdb":
		return openDuckDB(ctx, dsn)
	case "mysql", "mariadb":
		return openMySQL(ctx, dsn, readOnly, tunnel)
	case "sqlserver":
		return openSQLServer(ctx, dsn, readOnly, tunnel)
	case "cockroachdb":
		return openCockroach(ctx, dsn, tunnel)
	case "postgres", "postgresql":
	default:
		if (found && !strings.Contains(scheme, "=")) || !strings.Contains(dsn, "=") {
			return nil, errcode.InvalidProfile.New("unsupported connection string, see lazydb drivers")
		}
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errcode.InvalidProfile.New("invalid PostgreSQL connection string")
	}
	pool, err := openPGPool(ctx, cfg, tunnel)
	if err != nil {
		return nil, err
	}
	return &postgresBackend{pool, readOnly, tunnel}, nil
}

func openPGPool(ctx context.Context, cfg *pgxpool.Config, tunnel *sshtunnel.Tunnel) (*pgxpool.Pool, error) {
	if tunnel != nil {
		c := cfg.ConnConfig
		network, target := pgconn.NetworkAddress(c.Host, c.Port)
		if network != "tcp" || c.Host == "" {
			return nil, errcode.InvalidProfile.New("SSH requires a TCP host")
		}
		for _, fb := range c.Fallbacks {
			if fb.Host != c.Host || fb.Port != c.Port {
				return nil, errcode.InvalidProfile.New("SSH requires one database target")
			}
		}
		c.LookupFunc = func(_ context.Context, host string) ([]string, error) {
			return []string{host}, nil
		}
		c.DialFunc = tunnel.ForTarget(target).DialContext
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

type postgresBackend struct {
	*pgxpool.Pool
	readOnly bool
	tunnel   *sshtunnel.Tunnel
}

func (p *postgresBackend) Close() {
	p.tunnel.Close()
	p.Pool.Close()
}

func (p *postgresBackend) Driver() string        { return "postgres" }
func (p *postgresBackend) Database() string      { return p.Config().ConnConfig.Database }
func (p *postgresBackend) Host() string          { return p.Config().ConnConfig.Host }
func (p *postgresBackend) DefaultSchema() string { return "public" }
