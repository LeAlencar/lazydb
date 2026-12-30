package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"runtime"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lealencar/lazydb/internal/audit"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/secretref"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

func doctorGuide() any {
	return map[string]any{
		"offline_by_default": true,
		"ping":               "Requires --ping and one explicit target. No active profile or LAZYDB_DSN fallback.",
		"targets":            []string{"--conn NAME", "--dsn URL", "--sqlite FILE", "--demo"},
		"result":             "ok, checks (name, status, message, optional failure code and profile_index), optional driver. Failed checks go to stderr.",
	}
}

// Only fixed messages, indexes and recognized engine IDs reach the report.
// Even validation errors, profile names and driver hints can contain secrets.
type doctorCheck struct {
	Name         string `json:"name"`
	Status       string `json:"status"`
	Code         string `json:"code,omitempty"`
	Message      string `json:"message"`
	ProfileIndex *int   `json:"profile_index,omitempty"`
}

type doctorReport struct {
	OK     bool              `json:"ok"`
	Checks []doctorCheck     `json:"checks"`
	Driver string            `json:"driver,omitempty"`
	Error  map[string]string `json:"error,omitempty"`
}

func (r *doctorReport) add(name, status, message string) {
	r.Checks = append(r.Checks, doctorCheck{Name: name, Status: status, Message: message})
}

func (r *doctorReport) fail(name, code, message string) {
	if r.OK {
		r.Error = map[string]string{"code": code, "message": message}
	}
	r.OK = false
	r.Checks = append(r.Checks, doctorCheck{Name: name, Status: "error", Code: code, Message: message})
}

func (p printer) doctor(ctx context.Context, o options) int {
	r := doctorReport{OK: true}
	cfg := r.configuration()
	switch {
	case !o.ping:
		r.add("ping", "skipped", "Offline. Use --ping with an explicit target to check connectivity.")
	case !r.OK:
		r.add("ping", "skipped", "Fix the offline checks before connecting.")
	default:
		r.ping(ctx, cfg, o, p.audit)
		if r.Driver == "" {
			r.add("ping", "skipped", "Fix the target before connecting.")
		}
	}

	w, code := p.out, 0
	if !r.OK {
		w, code = p.err, 1
	}
	if p.machine {
		if err := json.NewEncoder(w).Encode(r); err != nil {
			return 1
		}
		return code
	}
	for _, c := range r.Checks {
		label := c.Name
		if c.ProfileIndex != nil {
			label = fmt.Sprintf("connections[%d]", *c.ProfileIndex)
		}
		if _, err := fmt.Fprintf(w, "%-7s  %-14s  %s\n", strings.ToUpper(c.Status), label, c.Message); err != nil {
			return 1
		}
	}
	return code
}

func (r *doctorReport) configuration() *config.Config {
	path, err := config.Path()
	if err != nil {
		r.fail("config", "config_path", "Set a valid user configuration directory and try lazydb config path.")
		return nil
	}
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		r.add("config", "ok", "No config.json found. Using defaults.")
		r.add("permissions", "skipped", "No config file to inspect.")
		return &config.Config{ActiveConnIndex: -1}
	case err != nil:
		r.fail("permissions", "config_access", "Check directory access for the location shown by lazydb config path.")
		return nil
	case !info.Mode().IsRegular():
		r.fail("config", "config_file", "Use a regular file at the location shown by lazydb config path.")
		return nil
	}
	switch {
	case runtime.GOOS == "windows":
		r.add("permissions", "skipped", "Check config.json access in Windows file properties.")
	case info.Mode().Perm()&0o400 == 0 || info.Mode().Perm()&0o077 != 0:
		r.fail("permissions", "config_permissions", "Restrict config.json to its owner with chmod 600 and check ownership.")
	default:
		r.add("permissions", "ok", "Config file mode permits owner access only.")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		r.fail("config", "config_read", "Check config.json ownership and read permissions.")
		return nil
	}
	// Reject JSON null here, even though decoding into a zero Config would succeed.
	var cfg *config.Config
	if err := json.Unmarshal(data, &cfg); err != nil || cfg == nil {
		message := "Use a JSON object in config.json. Check field types and SSH settings."
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			message = fmt.Sprintf("Fix the JSON syntax near byte %d in config.json.", syntax.Offset)
		}
		r.fail("config", "config_invalid", message)
		return nil
	}
	r.add("config", "ok", "Read config.json.")
	if cfg.ValidatePreferences() != nil {
		r.fail("preferences", "preferences_invalid", "Check appearance, keybindings, clients and snippets in config.json.")
	} else {
		r.add("preferences", "ok", "Appearance, keybindings and snippets are valid.")
	}
	// An omitted active_conn_index decodes to zero even with no saved profiles.
	valid := cfg.ActiveConnIndex >= -1 && cfg.ActiveConnIndex < max(1, len(cfg.Connections))
	if !valid {
		r.fail("profiles", "active_index", "Set active_conn_index to -1 or a zero-based index into connections.")
	}
	seen := make(map[string]bool)
	for i, c := range cfg.Connections {
		code, message := doctorProfile(c, seen[c.Name])
		seen[c.Name] = true
		if code != "" {
			r.fail("profiles", code, message)
			r.Checks[len(r.Checks)-1].ProfileIndex = &i
			valid = false
		}
	}
	if valid {
		r.add("profiles", "ok", "Checked saved profiles without resolving secrets.")
	}
	return cfg
}

func doctorProfile(c config.Connection, duplicate bool) (code, message string) {
	switch {
	case duplicate || config.ValidateConnectionName(c.Name) != nil:
		return "profile_name", "Use a unique, nonempty connection name without credentials."
	case c.Engine().ID == "":
		return "profile_driver", "Choose a supported driver ID from lazydb drivers."
	case c.Validate() == nil:
		return "", ""
	case c.SSH != nil && c.Driver == "sqlite":
		return "profile_ssh", "Remove SSH settings from the SQLite profile."
	case c.HasSecretRef():
		return "profile_secret_ref", "Check secret_ref or op_fields and remove conflicting connection settings."
	case c.Keyring != "":
		return "profile_keyring", "Check the keyring reference and remove conflicting inline settings."
	case c.Env != "":
		return "profile_env", "Set env to a valid environment variable name."
	case c.Driver == "sqlite":
		return "profile_file", "Set database to an existing SQLite file path."
	default:
		return "profile_invalid", "Check the host, port, database, username and ssl_mode fields."
	}
}

// The regular CLI accepts libpq settings that may rely on an implicit host.
// Doctor requires a server URL with a host, an existing local file or the demo.
func doctorDriver(dsn string) string {
	if dsn == db.DemoDSN {
		return "sqlite"
	}
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme == "" || u.Fragment != "" {
		return ""
	}
	if u.Scheme == "sqlite" || u.Scheme == "duckdb" {
		if u.User != nil || u.RawQuery != "" || (u.Path == "" && u.Opaque == "") {
			return ""
		}
		return u.Scheme
	}
	if u.Hostname() == "" {
		return ""
	}
	if u.Scheme == "postgresql" {
		u.Scheme = "postgres"
	}
	if u.Scheme == "postgres" {
		// pgx only recognizes lowercase URL prefixes. Other strings can
		// enter its keyword parser and inherit the default host.
		if !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://") ||
			u.Query().Has("host") || strings.Contains(u.Host, ",") {
			return ""
		}
	}
	return (config.Connection{Driver: u.Scheme}).Engine().ID
}

func (r *doctorReport) ping(ctx context.Context, cfg *config.Config, o options, op *audit.Operation) {
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	var ssh *sshtunnel.Config
	dsn := o.dsn
	switch {
	case o.name != "":
		index, err := cfg.ResolveConnection(o.name)
		if err != nil {
			r.fail("target", "profile_missing", "Choose a saved profile from lazydb connections or a valid alias from lazydb clients.")
			return
		}
		c := cfg.Connections[index]
		op.Target(c.Name, false)
		ssh = c.SSH
		dsn, err = c.ResolveDSNContext(ctx)
		if err != nil {
			switch {
			case errors.Is(err, context.DeadlineExceeded):
				r.fail("target", "timeout", "Secret lookup timed out.")
			case errors.Is(err, context.Canceled):
				r.fail("target", "canceled", "Secret lookup canceled.")
			case errors.Is(err, secretref.ErrProviderMissing):
				r.fail("target", "provider_missing", "Install the provider CLI and check PATH in the session running lazydb.")
			case c.HasSecretRef():
				r.fail("target", "secret_unavailable", "Check provider access, the reference and the URL or mapped fields.")
			default:
				r.fail("target", "keyring_unavailable", "Unlock the OS keyring and verify the saved entry for this profile.")
			}
			return
		}
		if dsn == "" {
			r.fail("target", "environment_missing", "Set the database URL in the environment variable referenced by this profile.")
			return
		}
	case o.sqlite != "":
		dsn = config.SQLiteDSN(o.sqlite)
	case o.demo:
		dsn = db.DemoDSN
	}
	r.Driver = doctorDriver(dsn)
	if r.Driver == "" {
		r.fail("driver", "driver_url", "Use a supported URL with a single explicit host or a local database file. See lazydb drivers.")
		return
	}
	r.add("driver", "ok", "Selected "+r.Driver+".")
	// Opening performs the driver ping or session metadata check. No catalog
	// browsing or application queries are necessary.
	pool, err := db.OpenWithSSH(ctx, dsn, true, ssh)
	if err == nil {
		pool.Close()
		r.add("ping", "ok", "Connection succeeded.")
		return
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		r.fail("ping", "timeout", "Connection timed out. Check reachability and --timeout.")
	case errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled):
		r.fail("ping", "canceled", "Connection check canceled.")
	case ssh != nil:
		r.fail("ping", "ssh_failed", "Check known_hosts, the SSH agent, forwarding permissions and database login.")
	case r.Driver == "sqlite":
		r.fail("ping", "sqlite_file", "Check that the SQLite file exists, is readable and contains a valid database.")
	case r.Driver == "duckdb" && !db.DuckDBAvailable:
		r.fail("ping", "duckdb_unavailable", db.DuckDBSetup)
	case r.Driver == "duckdb":
		r.fail("ping", "duckdb_file", "Check that the DuckDB file exists, is readable and has no active writer.")
	case errors.Is(err, os.ErrPermission) || loginDenied(err):
		r.fail("ping", "access_denied", "Verify credentials, database access and file permissions.")
	default:
		r.fail("ping", "connection_failed", "Check the database URL, host, port, TLS settings and login permissions.")
	}
}

func loginDenied(err error) bool {
	var pg *pgconn.PgError
	var my *mysql.MySQLError
	var ms interface{ SQLErrorNumber() int32 }
	switch {
	case errors.As(err, &pg):
		return strings.HasPrefix(pg.Code, "28") || pg.Code == "42501"
	case errors.As(err, &my):
		return my.Number == 1044 || my.Number == 1045
	case errors.As(err, &ms):
		return ms.SQLErrorNumber() == 18456 || ms.SQLErrorNumber() == 4060
	}
	return false
}
