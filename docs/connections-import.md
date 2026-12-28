# Import saved connections offline

For 1Password items in one vault, use the [selection and review workflow](1password-import.md)
to discover field IDs and require a matching review ID before saving.

Use one reviewed manifest to **add** several profiles. Copy the
[example manifest](profiles.example.json) to `profiles.json`. Point the
SQLite entry at an existing local file or remove that entry. Keep names
public and leave credentials out of the file.

```json
{
  "version": 1,
  "profiles": [
    {"name": "orders-live", "env": "ORDERS_DATABASE_URL", "production": true},
    {"name": "analytics", "env": "ANALYTICS_DATABASE_URL"},
    {"name": "archive", "sqlite": "./archive.db"}
  ]
}
```

Check the manifest and review the proposed names, sources and production flags.

```sh
lazydb connections import --file profiles.json --dry-run --json
```

```json
{
  "dry_run": true,
  "count": 3,
  "production_count": 1,
  "assigned_count": 0,
  "profiles": [
    {"name": "orders-live", "source": "env", "production": true},
    {"name": "analytics", "source": "env", "production": false},
    {"name": "archive", "source": "sqlite", "production": false}
  ]
}
```

A dry run writes nothing, including [audit logs](audit.md). To save this
batch, run the command again with `--apply` in the same working directory.
Apply reads the manifest and configuration again. Keep the reviewed file
unchanged and avoid concurrent edits to your configuration.

```sh
lazydb connections import --file profiles.json --apply --json
lazydb connections --json
```

The receipt has the same fields with `"dry_run": false`. Use `--format table`
for a terminal view. Both modes require one explicit mode flag. Use
`-f -` for piped or redirected stdin, for example to assign a new profile
to an **existing** [client workspace](clients.md) named `North`.

```sh
printf '%s\n' '{"version":1,"profiles":[{"name":"north-dev","env":"NORTH_DEV_URL","client":"North"}]}' |
  lazydb connections import -f - --dry-run --json
```

## Version 1 fields

The input is one UTF-8 JSON object up to 1 MiB with integer `version` equal
to `1` and an array of 1–1,000 `profiles`. Each profile requires a `name`
and **exactly one** source field.

| Field | Meaning |
| --- | --- |
| `name` | New, case-sensitive profile name, unique across this batch and saved profiles. |
| `env` | Name of a variable containing a complete database URL. Use ASCII letters, digits and underscores, starting with a letter or underscore. The URL determines the engine when you connect. |
| `secret_ref` | Public reference to a server URL. Use a scheme listed by `lazydb help connections add --json` under `secret-ref`. Unsupported providers fail validation. |
| `op_fields` | [1Password mapping](1password-fields.md#use-json-or-batch-import) with a driver, one item and field names. Plans show only the source type. |
| `sqlite` | Local path to an existing regular file. Relative paths resolve from the working directory. Lazydb checks file metadata and saves an absolute path. |
| `production` | Optional boolean, default `false`. Use `true` for each production alias to enable browser confirmation. |
| `client` | Optional exact name of one existing client. Omit for an ungrouped profile. The plan and receipt include this name and count the assignment. |

Profile and client names in the manifest can contain up to 128 Unicode
letters, numbers, combining marks, spaces, dots, hyphens and underscores.
Start with a letter, number or underscore. Omit trailing spaces and keyring
identifiers. Use public labels because plans and receipts show these names.

Unknown, repeated or incorrectly capitalized fields, nulls, raw URLs,
passwords, commands, copied keyring references and inline connection
settings are rejected. A build without `--secret-ref` rejects external
references. With 1Password support, for example, put the complete database
URL in a field and import only its reference. A manifest can mix sources.

```json
{"version":1,"profiles":[
  {"name":"north-prod","secret_ref":"op://work/north/database_url","production":true},
  {"name":"north-dev","env":"NORTH_DEV_URL"}
]}
```

Treat the manifest and configuration as private. References can reveal vault
and item names. Share the profile name with the agent.

## What changes

Neither mode resolves connection environment variables, opens the keyring,
runs a secret provider, runs SSH or opens a database. Variable values,
provider access, connectivity and SQLite contents remain unchecked. Plans
and receipts omit variable names, references and paths.

Apply appends the profiles in order and updates client memberships in one
atomic save. It preserves existing profiles, preferences and the active
selection. A first import leaves no active profile. Reimporting a name fails
the entire batch. Fix invalid saved settings, missing profile references
or ambiguous client ownership before importing. A symlink at `config.json`
or unknown settings also stop the import.

Validation or save failures leave the original configuration intact.
With `--json`, read the [error](errors.md) on stderr. An index such as
`profiles[1]` identifies the second entry. If stdout fails after a save,
check `lazydb connections --json` before retrying. Inspect flags and the
result schema with `lazydb help connections import --json`.
