package cli

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"github.com/spf13/pflag"
)

var opFieldFlags = []string{
	"op-driver", "op-host-field", "op-port-field", "op-database-field",
	"op-service-field", "op-username-field", "op-password-field",
}

var opDrivers = []string{"postgres", "mysql", "mariadb", "sqlserver", "oracle", "cockroachdb"}

func (o *options) opFlags(f *pflag.FlagSet) {
	m := &o.opFields
	f.StringVar(&m.Item, "op-item", "", "Public op://vault/item for connections add with --op-driver. Map field names only, never values")
	f.StringVar(&m.Driver, "op-driver", "", "Server driver for --op-item ("+strings.Join(opDrivers, ", ")+")")
	f.StringVar(&m.HostField, "op-host-field", "", "Host field name in --op-item (default host)")
	f.StringVar(&m.PortField, "op-port-field", "", "Port field name in --op-item (omit to use the driver's default port)")
	f.StringVar(&m.DatabaseField, "op-database-field", "", "Database field name in --op-item (default database, except Oracle)")
	f.StringVar(&m.ServiceField, "op-service-field", "", "Oracle service field name in --op-item (default service)")
	f.StringVar(&m.UsernameField, "op-username-field", "", "Username field name in --op-item (default username)")
	f.StringVar(&m.PasswordField, "op-password-field", "", "Password field name in --op-item (default password)")
}

// Apply conventional field names only during registration. Saved profiles
// and manifests always specify the full mapping, with an optional port.
func (o *options) prepareOPFields(f *pflag.FlagSet, duplicate string) error {
	if !f.Changed("op-item") && !slices.ContainsFunc(opFieldFlags, f.Changed) {
		return nil
	}
	m := &o.opFields
	if f.Arg(0) != "connections" || f.Arg(1) != "add" || f.NArg() != 3 || duplicate != "" ||
		m.Item == "" || m.Driver == "" || f.Changed("secret-ref") || f.Changed("env") || f.Changed("keyring") ||
		f.Changed("sqlite") || f.Changed("dsn") || f.Changed("demo") || f.Changed("conn") {
		return errors.New("use connections add NAME --op-item op://vault/item --op-driver DRIVER with one source and unique flags")
	}
	for _, flag := range opFieldFlags {
		if f.Changed(flag) && f.Lookup(flag).Value.String() == "" {
			return errors.New("supply a nonempty 1Password field name or omit the flag")
		}
	}
	m.HostField = cmp.Or(m.HostField, "host")
	m.UsernameField = cmp.Or(m.UsernameField, "username")
	m.PasswordField = cmp.Or(m.PasswordField, "password")
	if m.Driver == "oracle" {
		m.ServiceField = cmp.Or(m.ServiceField, "service")
	} else {
		m.DatabaseField = cmp.Or(m.DatabaseField, "database")
	}
	if err := m.Validate(); err != nil {
		return profileError(err)
	}
	return nil
}
