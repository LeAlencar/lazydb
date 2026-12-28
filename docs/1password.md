# Connect with a 1Password field

If your item already has [separate database fields](1password-fields.md),
use `--op-item` and `--op-driver` to reuse them.

To register multiple items in one operation, [select profiles from a vault](1password-import.md)
and review them offline before saving.

For provider validation, use the [disposable vault smoke test](1password-smoke.md).
Normal tests use a fake CLI and require no 1Password account.

Give lazydb a public reference to a field containing **one complete server
database URL**. Give the agent just the saved profile name. Anyone able to
run arbitrary commands as the authenticated user may also be able to read
the field, so keep that account separate from an untrusted agent.

## Set up privately

1. In 1Password, create a field such as `database_url` on an item in a
   restricted vault. Enter the full URL there using a dedicated database
   role with only the permissions needed. Use `lazydb drivers` to see URL
   shapes. Include the host and percent-encode special characters in the
   username and password.
2. Install the official [1Password CLI](https://developer.1password.com/docs/cli/)
   on the machine running lazydb. Use a trusted `PATH`. The
   [connection manager's field picker](1password-picker.md) and live
   connections need the executable. Manual reference entry works offline.
3. Save a profile from a trusted terminal. The reference is visible in
   config, shell history and process arguments. Use nonsensitive names or
   IDs for its three components.

```sh
lazydb connections add acme-prod --secret-ref op://work/acme/database_url --production
lazydb config check --json
lazydb connections --json
```

Alternatively, add this object to the `connections` array in the file
shown by `lazydb config path`.

```json
{
  "name": "acme-prod",
  "secret_ref": "op://work/acme/database_url",
  "production": true
}
```

Use `op://vault/item/field`. Each name or ID can contain ASCII letters,
digits, dots, hyphens, underscores and interior spaces. Quote references
containing spaces. Use IDs for unsupported characters. The whole URL form
excludes sections, query parameters and substitutions. See [1Password reference syntax](https://developer.1password.com/docs/cli/secret-reference-syntax/).

Keep the driver and all database settings in the URL. Use a supported
server scheme with one explicit host. SQLite, the demo, keyword strings
and PostgreSQL host or service overrides are rejected. A profile can also
carry an [SSH route](ssh.md) and required report masks. Omit `env`,
`keyring` and inline database settings.

## Connect from a terminal

In a private shell, follow the [manual sign-in instructions](https://developer.1password.com/docs/cli/sign-in-manually/).
For example, with a manually configured account in Bash, turn off shell
tracing and authenticate before starting lazydb.

```sh
set +x
export OP_BIOMETRIC_UNLOCK_ENABLED=false
eval "$(op signin)"
lazydb doctor --ping --conn acme-prod --json
lazydb --conn acme-prod
op signout
```

Keep the session private. Avoid printing the field to check access. In
the browser, select the saved profile or use `--conn`. **Ctrl+X** cancels
a connection attempt. **F12** reconnects using a fresh read of the same
reference and the original SSH route. Review the target before submitting
SQL. `--production` adds confirmation in the browser only.

## Run unattended

Provision a [1Password service account](https://developer.1password.com/docs/service-accounts/use-with-1password-cli/)
with read access limited to the necessary vault. Have the service manager
inject `OP_SERVICE_ACCOUNT_TOKEN` privately into the lazydb process. Keep
tokens out of arguments, prompts, logs, profile files and MCP client JSON.
Use an isolated environment without unrelated 1Password credentials.

```sh
lazydb --conn acme-prod ping --json
lazydb mcp --conn acme-prod
```

The MCP process opens one pool for the selected profile. To limit tools,
start it with [`lazydb mcp --policy FILE`](mcp-policy.md) and set
`profile = "acme-prod"` in the policy. Expose only the MCP transport to the
agent. Restrict shell, environment and configuration access separately.

## Rotation and failures

The CLI runs [`op read`](https://developer.1password.com/docs/cli/reference/commands/read/)
directly for the selected connection, with stdin disconnected and provider
diagnostics discarded. It disables the CLI cache, debug output and desktop
unlock prompts for that read. The URL limit is 64 KiB. The lookup has a
10-second deadline or the caller's remaining time, whichever is shorter.
If it fails, check the executable, account session, vault permissions,
reference and field format privately. There is no credential fallback.

New CLI invocations, new browser tabs, reconnects and new watch pools read
the current value. Existing pools keep their connections. Restart MCP after
rotation. A changed URL invalidates the old session fingerprint, so lazydb
will leave previous drafts and table state unloaded. Profile listing, validation,
offline doctor, help and report planning never contact the provider.
`lazydb connections remove acme-prod --yes` removes the local profile and
leaves the vault item intact.
