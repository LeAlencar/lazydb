# Connect with fields from one 1Password item

Use an existing database item with separate fields for the host, database
or service, username and password. The port is optional. Keep the raw
values in 1Password, including punctuation in credentials. Lazydb builds
the URL in memory when it opens a connection.

## Register a profile offline

For an item with fields named `host`, `database`, `username` and
`password`, supply the item reference and driver.

```sh
lazydb connections add acme-prod --op-item op://work/acme --op-driver postgres --production
lazydb config check --json
lazydb connections --json
```

Use field **names or IDs only** on the command line. They appear in
process arguments, shell history and the saved configuration. For example,
an Oracle item might keep its host under the `Network` section, use a
nonstandard port, and call its service field `PDB`.

```sh
lazydb connections add orders --op-item 'op://Team 1/Orders' --op-driver oracle \
  --op-host-field 'Network/Server Name' --op-port-field port --op-service-field PDB
```

| CLI flag | Key in `op_fields` | CLI behavior when omitted |
| --- | --- | --- |
| `--op-item` | `item` | Required, use `op://vault/item` |
| `--op-driver` | `driver` | Required, use `postgres`, `cockroachdb`, `mysql`, `mariadb`, `clickhouse`, `sqlserver` or `oracle` |
| `--op-host-field` | `host_field` | Read `host` |
| `--op-port-field` | `port_field` | Use the driver port without reading a port field |
| `--op-database-field` | `database_field` | Read `database` for all drivers except Oracle |
| `--op-service-field` | `service_field` | Read `service` for Oracle only |
| `--op-username-field` | `username_field` | Read `username` |
| `--op-password-field` | `password_field` | Read `password` |

Choose a distinct field or `section/field` within that item for each role.
Use ASCII letters, digits, dots, hyphens, underscores and interior spaces.
Quote names with spaces. Prefer IDs for ambiguous or unsupported names.
Lazydb rejects substitutions, templates, query parameters, extra path
components and references to other items. See
[1Password secret reference syntax](https://developer.1password.com/docs/cli/secret-reference-syntax/).

## Use JSON or batch import

The equivalent profile for the first command goes in the `connections`
array of the file shown by `lazydb config path`. You can also put this
object in the `profiles` array of a [version 1 import](connections-import.md).
Specify every field name in JSON except the optional `port_field`. For
Oracle replace `database_field` with `service_field`.

```json
{
  "name": "acme-prod",
  "production": true,
  "op_fields": {
    "driver": "postgres",
    "item": "op://work/acme",
    "host_field": "host",
    "database_field": "database",
    "username_field": "username",
    "password_field": "password"
  }
}
```

Keep the driver inside `op_fields`. Choose one source per profile. Omit
`secret_ref`, `env`, `keyring`, SQLite and inline database settings.
Saved profiles can also carry an [SSH route](ssh.md) and required report
masks. Use `--client NAME` at registration to assign an existing client.

## Open and rotate

Use a restricted database role and follow the [private sign-in or service
account instructions](1password.md#connect-from-a-terminal) on the machine
running lazydb. Share only the profile name with an agent.

```sh
lazydb doctor --ping --conn acme-prod --json
lazydb --conn acme-prod
lazydb mcp --conn acme-prod
```

Lazydb runs [`op read --no-newline`](https://developer.1password.com/docs/cli/reference/commands/read/)
once per selected field, in sequence. The reads share a ten-second limit
and honor a shorter caller deadline. **Ctrl+X** cancels a browser attempt.
A missing, empty, malformed or inaccessible field fails the connection
without falling back to another profile or environment variable. All
fields must contain single-line UTF-8 text without control characters.
The encoded URL must fit within 64 KiB.

- Use one DNS name, IPv4 address or IPv6 address such as `2001:db8::42`
  or `[2001:db8::42]`. Keep the port separate. A mapped port must contain
  an integer from 1 through 65535. The defaults are 5432 for PostgreSQL,
  26257 for CockroachDB, 3306 for MySQL and MariaDB, 1433 for SQL Server,
  1521 for Oracle and 8443 for ClickHouse.
- Enter the database name or Oracle service, such as `orders.example`.
  MySQL, MariaDB and ClickHouse names cannot contain slashes. PostgreSQL and
  CockroachDB names cannot start with one. Oracle services start with an
  ASCII letter, digit or underscore and may also contain dots, hyphens,
  `$` and `#`.
- Enter credentials literally. Lazydb encodes reserved characters and
  leaves connection options at the driver's defaults. Use a
  [complete URL reference](1password.md) for custom TLS or other supported
  URL settings.

New pools, including browser reconnects and new watch pools, read fresh
values. Existing pools keep their credentials. Restart a running MCP
session to pick up changes. Reads are separate, so retry after an item
update finishes if a rotation overlaps a connection attempt. Check the
target before running SQL. Production confirmation applies in the browser.
CLI and MCP operations retain their usual read-only restrictions.
