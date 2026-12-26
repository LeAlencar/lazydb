# Use a saved connection without sharing credentials

Set up the profile yourself in a private terminal on the machine that will
run lazydb. Choose a public name such as `client-acme`. Give the database
account only the access needed for the task.

```sh
lazydb connections add client-acme --keyring --production
lazydb --conn client-acme ping --json
```

Wait for the hidden prompt, enter one [database URL](../README.md#connect)
and press **Enter**. Percent-encode special characters in credentials.
**Ctrl+C** cancels. Keep the URL out of chat, shell arguments, screenshots
and logs. For unattended provisioning, pipe one URL from a trusted secret
manager to the same command on stdin. A trailing newline is optional.
The add command saves the URL without connecting. Use `ping` to check access.

The optional `--production` flag enables SQL confirmation in the interactive
browser. It does not change the database account's privileges.

## Give an agent the profile name

A request can be as short as “Use lazydb with `--conn client-acme`. Run
the query in `revenue.sql` and save CSV and HTML reports.”

```sh
lazydb connections --json
lazydb --conn client-acme report -f revenue.sql --csv revenue.csv --html revenue.html
```

See [reports](reports.md) for output limits and file handling. To give an
[MCP client](mcp.md) a single read-only target, set its command to `lazydb`
and arguments to `["mcp", "--conn", "client-acme"]`. The process needs
access to the same user configuration and unlocked keyring. A remote agent
without that access cannot use a profile by name alone.

The profile keeps credentials out of the conversation. A program with
permission to read the same keyring can still retrieve them. If an agent
only needs query access, expose the MCP tools and restrict its shell access.
Review which data may be included in results and exported files.

## Storage and availability

- Linux uses Secret Service on the user's D-Bus session. macOS uses Keychain.
  Windows uses Credential Manager.
- The keyring holds the full URL. The profile in `config.json` contains its
  name, a random reference and the optional production flag. Keep the name
  and reference together. Copying or renaming the profile does not move
  the keyring entry.
- Run `lazydb --conn client-acme` to open the browser. Press **a** in the
  connection manager to create another profile. Server forms save connection
  details in the OS keyring. SQLite file and environment profiles still save
  only a path or variable name.
- If access fails, unlock the keyring and retry from the same user session.
  lazydb never switches the profile to plaintext storage or falls back to
  `LAZYDB_DSN`. For a host without a keyring, provision a separate
  environment profile with `lazydb connections add staging --env STAGING_URL`.
  Supply the value privately in the process environment.

## Migrate or remove a profile

Close other lazydb sessions before changing saved profiles. Older server
profiles can contain plaintext passwords. To move one into the keyring, run

```sh
lazydb connections migrate client-acme --keyring --yes
```

Migration is explicit and applies to a single inline server profile. lazydb
reads back the saved URL before replacing the profile, preserving the active
selection and production flag. Previous copies of the config, including
backups, may still contain the old password.

```sh
lazydb connections remove client-acme --yes
```

Removal deletes the profile and its matching keyring entry. It leaves the
database and database account intact. If the entry is missing, remove the
stale profile and add it again. If lazydb detects a shared reference or a
mismatched entry, it refuses deletion. Check the original profile name and
reference before retrying. A locked keyring may need to be unlocked first.
