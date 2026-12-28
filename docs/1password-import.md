# Import selected profiles from one 1Password vault

Use a trusted terminal. Only `connections op-list` needs an authenticated
[1Password CLI](1password.md#connect-from-a-terminal). Skip discovery if
you already know the IDs. Review and apply work offline, including on a
machine without `op`. Keep IDs, titles, field labels and the selection file
private. Give agents only the saved profile names.

## Choose items and fields

Use the exact vault ID from 1Password. The examples use short synthetic IDs.
For a vault with ID `v2`, list its Database items, then inspect only the two
items you chose.

```sh
lazydb connections op-list v2 databases
lazydb connections op-list v2 fields i1 i2
```

The first command runs [`op item list`](https://developer.1password.com/docs/cli/reference/management-commands/item/#item-list)
with the vault and Database category. The second runs `op item get` for
each specified ID in that vault. You can also specify an item from another
category by its known ID. Neither command lists vaults or saves profiles.
Use `--json` for a `choices` array containing `item`, optional `field` and
`label`. Check IDs when labels repeat. An unsafe or missing label appears
as its ID. For example, if two fields are labeled Server, choose the ID of
the intended host, such as `h2`.

Use 1–32 distinct item IDs per field lookup. IDs must start with an ASCII
letter or digit and contain up to 64 ASCII letters, digits, dots, hyphens
or underscores. Each provider call allows 10 seconds and 2 MiB of output.
The command allows 30 seconds and 4,096 choices in total. **Ctrl+C** cancels
a lookup. A timeout, ambiguous ID, malformed or oversized response or
failed item lookup discards the entire list. Check installation, session
and vault access privately. Try fewer items for a large field list.

The provider may include values in item JSON. Lazydb discards those
properties, response buffers and provider diagnostics. It never runs
`op read` during discovery, review or apply. Use public labels because
the discovery commands display them.

## Prepare a private selection

Create `selection.json` with one vault and one entry per selected item.
Change the IDs and public profile names. This example assigns the first
profile to an [existing client](clients.md) called North. Omit `client`
for an ungrouped profile.

```json
{
  "version": 1,
  "vault": "v2",
  "profiles": [
    {
      "name": "orders",
      "item": "i1",
      "fields": {"driver": "postgres", "host_field": "h2", "password_field": "p1"},
      "client": "North",
      "production": true
    },
    {"name": "archive", "item": "i2", "url_field": "f2"}
  ]
}
```

Choose one source per profile.

- `fields` takes a [driver and optional field overrides](1password-fields.md#register-a-profile-offline).
  Choose `postgres`, `cockroachdb`, `mysql`, `mariadb`, `clickhouse`, `sqlserver` or `oracle`.
  The defaults
  are `host`, `username`, `password` and `database` (`service` for Oracle).
  To use a port from the item, set `port_field`. Otherwise the driver
  supplies its default port. Use a distinct field name, ID or
  `section/field` for each role. Keep `item` at the profile level.
- `url_field` names one field containing a [complete server URL](1password.md).
  Use a field name or ID without a section. The review shows `from_url`
  because the driver becomes known only when connecting.

Keep raw URLs and credentials out of the selection. Set `production` to
`true` to require confirmation in the browser. It defaults to `false`.
The [offline importer](connections-import.md#version-1-fields) limits apply
to public names, UTF-8 JSON size (1 MiB) and batch size (1–1,000 profiles).
Unknown keys, duplicate keys, nulls and invalid references fail validation.
Neither offline step checks whether an item or field exists.

## Review and apply

```sh
lazydb connections import-op -f selection.json --dry-run --format table
```

Review the selection file alongside the plan. The plan omits all selectors.
Check names, drivers, production guards and client assignments. A dry run
writes nothing. A completed review exits successfully even if it finds
conflicts. With `--json`, check that `conflicts` is zero and `review_id` is
present. Repeated item IDs, duplicate or already saved names and missing
clients block the entire batch. Correct the indicated rows and review again.

Only after review, copy the ID from that dry run into the apply command.

```sh
lazydb connections import-op -f selection.json --apply --review-id REVIEW_ID
lazydb connections --json
```

The ID binds the exact file bytes, expanded field mappings, saved profile
names and production flags, and client names and memberships. Even whitespace
changes require another review. Both modes accept `-f -` for redirected
input. The ID detects changed plans and grants no permissions. Avoid
concurrent edits to the configuration during apply.

Apply revalidates the selection and current configuration. One atomic
save appends only the validated references, public settings and client
assignments, preserving existing profiles and the active selection.
If receipt output fails after saving, check `connections --json` before
retrying. The next connection attempt reads the current values privately.
