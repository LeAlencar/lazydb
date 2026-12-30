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

## Onboard a client with several environments

For a single client use version 2. This synthetic example works offline
without installing `op`. The two items could both be titled Warehouse.
Use their distinct IDs and check field IDs against your private selection.
Keep the following placeholders in `north.json` to try a preview.

```json
{
  "version": 2,
  "vault": "v2",
  "client": {"name": "North", "create": true},
  "profiles": [
    {
      "name": "north-test", "alias": "qa", "item": "i1",
      "fields": {"driver": "postgres", "host_field": "h2", "password_field": "p1"}
    },
    {
      "name": "north-live", "alias": "prod", "item": "i2",
      "url_field": "f2", "production": true,
      "required_report_masks": {"Sales-2": ["private_email", "phone"]}
    }
  ]
}
```

```sh
lazydb connections import-op -f north.json --dry-run --json
```

Expect `client_action` of `create`, two profiles and zero conflicts in
an empty configuration. Check each alias, the production flag and
`mask_counts` against the selection. This example requires two labels on
the saved report `Sales-2` for `north-live` only. The review omits column
labels. The existing [profile mask rules](masking.md#require-masks-on-a-saved-profile)
apply. Review checks syntax offline. It cannot check installed templates or
result labels, and masks do not restrict direct SQL.

- Use `create: true` only for a new client. To add environments to one
  existing client, use its exact name and `create: false` (`extend` in
  the plan). Omit per-profile `client`. No profiles or aliases are replaced.
- Give each profile a new, globally unique name and a unique
  [short alias](clients.md#choose-a-profile-with-a-short-alias) in this
  client. Use public names up to 128 characters. Aliases cannot have
  spaces. An exact saved name like `North/prod` blocks the same alias.
- Use one item per environment. Reusing a saved item from the same vault,
  even with another profile name or field, blocks version 2. This check
  compares the supplied IDs ignoring case. Offline review cannot equate
  titles with IDs or detect changes inside the vault.

For a real setup replace the placeholders, repeat the dry run and review
the new ID. Only then apply and inspect the aliases offline.

```sh
lazydb connections import-op -f north.json --apply --review-id REVIEW_ID --json
lazydb clients North --json
```

The same atomic save creates or extends North, registers both profiles
and maps `North/qa` and `North/prod`. A second apply fails. Version 2
also binds the review to client aliases, existing reference and mask
settings, the active index and the configuration file size and modification
time. Apply checks the loaded settings again just before replacement.
Avoid concurrent edits. If the selection or configuration changes, start
with a fresh review.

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
