# Diagnose configuration and connectivity

Run the offline checks, then try a connection to the in-memory demo.

```sh
lazydb doctor --format table
lazydb doctor --ping --demo --json
```

`doctor` checks the JSON file, appearance, snippets, keybindings, saved
profile fields, driver IDs, SSH settings and duplicate names. A missing
file uses defaults. On Unix, the file must be readable by its owner and
grant no access to group or others. Use `lazydb config path` to locate it
and `chmod 600` on the file to restrict access. On Windows, review the file
permissions yourself. Doctor never changes the configuration.

## Test a target

A ping requires `--ping` and exactly one target. For example, if you have
a saved profile named `staging`, run the following command.

```sh
lazydb doctor --ping --conn staging --timeout 5s --json
```

- `--conn NAME` uses that profile's environment variable, [keyring](keyring.md)
  entry, [1Password reference](1password.md) or inline settings and preserves
  its [SSH route](ssh.md).
  A [client alias](clients.md) such as `--conn acme/prod` selects the same
  saved profile as its exact name.
- `--sqlite FILE` opens an existing file read-only. `--demo` uses memory.
- `--dsn URL` accepts a database URL. Prefer saved profiles to keep secrets
  out of shell history and process listings. For server connections,
  including saved profiles, supply a URL with an explicit host. PostgreSQL
  requires one host in the URL authority. Keyword strings and `host`
  overrides in the query string are rejected.

Doctor never selects the active profile or falls back to `LAZYDB_DSN`.
Offline checks leave environment variables, keyring entries and secret
references unresolved.
A failed offline check skips the ping. Otherwise the driver opens the target,
checks the connection or reads session metadata and closes it. The default
connection deadline is 15 seconds. Doctor never reads application tables.
A successful ping does not establish access to any particular table.

## Read the result

Piped output defaults to JSON. Use `--json` to request it in a terminal.

| Exit | Stream | Meaning |
| --- | --- | --- |
| 0 | stdout | All requested checks passed |
| 1 | stderr | A check failed |
| 2 | stderr | Invalid usage, such as `--ping` without a target |

The report has `ok`, an ordered `checks` array and a `driver` ID when
selected. Each check has a `name`, a `status` of `ok`, `skipped` or `error`,
and a `message`. Failed checks include a `code` such as `config_permissions`,
`profile_driver`, `profile_secret_ref`, `provider_missing`, `secret_unavailable`,
`environment_missing` or `timeout`. During an explicit ping,
`provider_missing` identifies a CLI missing from PATH. A provider read
that returns no usable value reports `secret_unavailable`. See the
[browser reconnection guide](reconnect.md#review-a-secret-connection).
A `profile_index` points
to a zero-based entry in `connections`. Diagnostics omit profile names,
paths, database details, credentials and raw server messages.

On exit 1, `error.code` and `error.message` describe the first failure.
Inspect `checks` for all findings. Usage errors return the usual
`error.message` without a report.
