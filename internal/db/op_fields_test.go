//go:build !windows

package db

import (
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/secretref"
	"github.com/microsoft/go-mssqldb/msdsn"
	go_ora "github.com/sijms/go-ora/v2"
)

// Exercise the actual driver parsers as well as lazydb's URL handling.
// No network access or installed secret provider is needed.
func TestOPFieldsDriverConfig(t *testing.T) {
	const item = "op://Team 1/DB-prod"
	const host = "2001:db8::42"
	const username = "u:@/?#%+&=; é"
	const password = " do_not_emit!:@/?#%+&=; 雪?tls=false&encrypt=false "
	const database = "sales ?host=other&tls=false&encrypt=false#%+"
	dir, err := filepath.Abs("../secretref/testdata")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("LAZYDB_FAKE_LOG", filepath.Join(t.TempDir(), "calls"))
	t.Setenv("LAZYDB_FAKE_REF", item)
	t.Setenv("LAZYDB_FAKE_MODE", "")
	t.Setenv("LAZYDB_FAKE_USER", username)
	t.Setenv("LAZYDB_FAKE_PASSWORD", password)
	t.Setenv("LAZYDB_FAKE_PORT", "15432")
	t.Setenv("PGPORT", "1234")
	for _, engine := range config.Engines {
		if engine.ID == "sqlite" {
			continue
		}
		t.Run(engine.ID, func(t *testing.T) {
			fields := secretref.OPFields{
				Item: item, Driver: engine.ID, HostField: "Network/Server Name",
				UsernameField: "username", PasswordField: "password",
			}
			name := database
			if engine.ID == "oracle" {
				fields.ServiceField = "service"
				name = "sales.service_1"
			} else {
				fields.DatabaseField = "database"
			}
			t.Setenv("LAZYDB_FAKE_DB", name)
			for _, explicit := range []bool{false, true} {
				port := engine.Port
				t.Setenv("LAZYDB_FAKE_HOST", host)
				if explicit {
					fields.PortField, port = "port", 15432
					t.Setenv("LAZYDB_FAKE_HOST", "["+host+"]")
				}
				c := config.Connection{Name: "reader", OPFields: fields}
				dsn, err := c.ResolveDSNContext(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				u, err := url.Parse(dsn)
				if err != nil || u.Scheme != engine.ID || u.RawQuery != "" || u.Fragment != "" ||
					u.Host != net.JoinHostPort(host, strconv.Itoa(port)) || strings.Contains(dsn, password) {
					t.Fatal("invalid options, URL or host")
				}
				switch engine.ID {
				case "postgres", "cockroachdb":
					parse := pgxpool.ParseConfig
					if engine.ID == "cockroachdb" {
						parse = cockroachConfig
					}
					cfg, err := parse(dsn)
					if err != nil {
						t.Fatal("pgx rejected URL")
					}
					pg := cfg.ConnConfig
					if pg.Host != host || int(pg.Port) != port || pg.User != username || pg.Password != password || pg.Database != name {
						t.Fatal("pgx changed fields")
					}
				case "mysql", "mariadb":
					driver, cfg, err := mysqlConfig(dsn)
					if err != nil || driver != engine.ID || cfg.Addr != u.Host || cfg.User != username || cfg.Passwd != password ||
						cfg.DBName != name || cfg.TLSConfig != "true" || cfg.MultiStatements || cfg.AllowAllFiles {
						t.Fatal("incorrect MySQL or MariaDB driver settings")
					}
				case "sqlserver":
					cfg, err := sqlServerConfig(dsn)
					if err != nil || cfg.Host != host || int(cfg.Port) != port || cfg.User != username || cfg.Password != password ||
						cfg.Database != name || cfg.Instance != "" || cfg.Encryption != msdsn.EncryptionRequired || cfg.TLSConfig.InsecureSkipVerify {
						t.Fatal("incorrect SQL Server driver settings")
					}
				case "oracle":
					u, err := oracleURL(dsn)
					if err != nil {
						t.Fatal(err)
					}
					cfg, err := go_ora.ParseConfig(u.String())
					if err != nil || cfg.UserID != username || cfg.Password != password || cfg.ServiceName != name ||
						len(cfg.Servers) != 1 || cfg.Servers[0].Addr != host || cfg.Servers[0].Port != port {
						t.Fatal("incorrect Oracle driver settings")
					}
				}
			}
			for _, key := range []string{"HOST", "PORT", "DB", "USER", "PASSWORD"} {
				t.Run("empty_"+key, func(t *testing.T) {
					t.Setenv("LAZYDB_FAKE_"+key, "")
					c := config.Connection{Name: "reader", OPFields: fields}
					if dsn, err := c.ResolveDSNContext(t.Context()); err == nil || dsn != "" || strings.Contains(err.Error(), "do_not_emit") {
						t.Fatal("missing field led to fallback or disclosure")
					}
				})
			}
		})
	}
}
