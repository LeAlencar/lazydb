# Connect through an SSH jump host

SSH is optional and belongs to a saved connection. Use it when the database
is reachable from a jump host. Use the database's real hostname and port in
the database URL, for example
`postgres://reader@db.internal.example:5432/orders?sslmode=verify-full`.
The jump host resolves that name. A database host of `localhost` means the
jump host itself.

## Set up a profile

1. Load the SSH identity into your system agent. The lazydb process needs
   access to its Unix socket via `SSH_AUTH_SOCK`. The jump host must allow
   TCP forwarding to the database.
2. Verify the jump host's public key with your administrator and provision
   it in `~/.ssh/known_hosts` or another trusted OpenSSH known_hosts file.
   For port 2222 the entry uses `[jump.example]:2222`.
3. Save the connection using an existing environment variable, a
   [1Password reference](1password.md) or the [OS keyring](keyring.md).
   Choose one of the following examples.

```sh
lazydb connections add orders --env ORDERS_URL --ssh reader@jump.example

lazydb connections add billing --keyring --production \
  --ssh reader@jump.example:2222 \
  --ssh-known-hosts "$HOME/.ssh/billing_known_hosts"
```

For `--keyring`, enter the **database URL** at the hidden prompt or pipe it
from a trusted secret manager. The SSH options apply only to
`connections add`. Saving and listing profiles are offline operations.
No SSH password, private key file or private key contents are accepted.
The agent signs locally and is never forwarded.

Give an agent the saved name. The process using it needs access to the same
configuration, agent socket, known_hosts file and database credentials.

```sh
lazydb --help --json
lazydb connections --json
lazydb --conn orders ping --json
lazydb --conn orders schemas --json
printf '%s\n' 'SELECT 1' | lazydb --conn orders query --json
```

All database commands, including `report` and `mcp`, use the saved route.
`connections --json` returns names only. Use `--timeout` to bound CLI
connection setup, including agent authentication and database login.
MCP keeps its tunnel open after setup and applies the timeout to each call.

## Configuration and interactive use

Run `lazydb config path` to find the file. This example shows a complete
environment profile. You can also add the same `ssh` object to an existing
keyring, secret reference or inline server profile. Migrating inline
credentials to the keyring preserves the route.

```json
{
  "connections": [
    {
      "name": "orders",
      "env": "ORDERS_URL",
      "ssh": {
        "user": "reader",
        "host": "jump.example",
        "port": 22,
        "known_hosts": "/home/operator/.ssh/known_hosts"
      }
    }
  ],
  "active_conn_index": 0
}
```

- `user` and `host` are required. Use a DNS name or IP address. In
  `--ssh`, enclose IPv6 addresses in brackets, as in `reader@[::1]:2222`.
- Omit `port` for 22. Omit `known_hosts` for the user's default file.
  Explicit file paths must be absolute. The selected file is the sole
  source of host trust. Missing files, unknown hosts, changed keys and
  revoked keys fail the connection. Check key changes independently.
- `lazydb config check` validates the settings offline. Use `ping` to
  check the actual route. The SSH fields are public profile metadata.
  Keep secrets out of them and out of profile names.
- Open `lazydb --conn orders` or select a profile marked **SSH** in the
  connection manager. Configure SSH via the CLI or the config file.
  Duplicating a tab opens an independent tunnel. Opt-in query history
  distinguishes SSH users and jump addresses for the same database URL.
  Closing a tab or exiting closes its tunnel. Reopen the profile after a
  disconnect. A failed tunnel never falls back to a direct connection.
- Omit the `ssh` object for direct connections. One-off `--dsn` and
  `LAZYDB_DSN` targets do not inherit a saved profile's SSH settings.

## Database support and TLS

lazydb uses one SSH transport per database pool and a private
`direct-tcpip` channel per database connection. It opens no local
listening port. SSH protects the connection as far as the jump host.
Database TLS settings remain in effect all the way to the target. Use
a certificate valid for the database hostname and configure the driver's
trust roots on the machine running lazydb.

| Engine | Behavior over SSH |
| --- | --- |
| PostgreSQL | Use a single TCP host. Use `sslmode=verify-full` and the appropriate `sslrootcert` for hostname and certificate verification. The driver's default TLS mode can allow plaintext. |
| MySQL and MariaDB | The default `tls=true` verifies the database certificate against the database hostname. |
| SQL Server | TCP with a fixed port (1433 by default). Encryption is on by default. Existing certificate and hostname settings are preserved. Leave `TrustServerCertificate` off for verification. |
| Oracle | Same TCP service URL as a direct connection. lazydb's Oracle driver configuration does not offer TLS or wallet options, so the jump host to database segment requires a trusted network. |

SQLite, the demo database, Unix database sockets, multiple destinations,
and redirects to other endpoints are unsupported. SSH uses a single jump
host and the keys available from the local agent. OpenSSH config aliases,
ProxyJump chains, password prompts and native Windows agent named pipes
are unsupported.
