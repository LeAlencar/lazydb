# Reuse a saved result offline

Use `analysis save` only when the operator wants to keep an existing result
on this machine. Ordinary queries, `render`, `stats` and MCP calls never
save analyses. The `analysis` commands do not select a profile, read credentials,
run the supplied text or contact a database.

## Try a masked handoff

This shell example uses synthetic data and `jq`. Both columns called
`email` are masked, including the second one. The NULL stays NULL. The
empty city stays empty. The result is **partial** because the producer
set `truncated` to true.

```sh
set -eu
result='{"columns":["email","email","city","total"],"rows":[["a","b","Belém","12.50"],[null,"c","","4"]],"truncated":true}'
saved=$(printf '%s\n' "$result" | lazydb analysis save --mask email --ttl 10m --json)
id=$(printf '%s\n' "$saved" | jq -er .id)
lazydb analysis inspect "$id" --json
lazydb analysis read "$id" --json | lazydb render --format table
lazydb analysis read "$id" --json | lazydb stats --column total --metrics sum --json
lazydb analysis delete "$id" --json
```

Save and inspect return the opaque `id`, UTC `captured_at` and `expires_at`,
`row_count`, `column_count`, `masked_columns` (zero-based indexes, here
`[0,1]`), `truncated` and `completeness` (`complete` or `incomplete`). They
omit labels and values. Treat the ID as private. It only works with the
same user's local store. There is no MCP tool or grant for saved data.

Only `analysis read` emits the saved rows. Use `--json` for all supplied rows
in the positional [render](render.md) format. The table preview shows at
most 200 rows and flags any truncation. JSON preserves the original
truncation flag. The [statistics](stats.md) above describe only those
two rows. Repeat `--mask email` on `stats` to omit those columns if
summarizing the entire result. A new save from a read needs its own
mask declarations. The replacements cannot be reversed.

## Input and retention

- Supply trusted UTF-8 positional JSON on stdin with ordered `columns`,
  `rows` and a boolean `truncated`. If present, `row_count` must match.
  A missing flag cannot establish completeness. Numbers and booleans
  become text as in `render`. Duplicate labels, NULLs and empty strings
  remain distinct. The input limits are 16 MiB, 100,000 rows, 256 columns,
  500,000 cells and 256 bytes per label.
- Only the positional result survives. Extra envelope fields such as SQL,
  connection details, paths and page tokens are discarded. Review labels
  and cells before saving. They are data and may themselves contain secrets.
  No profile masks apply. Repeat `--mask LABEL` or supply a comma-separated
  list. Every selector must match. Matching ignores case and surrounding
  spaces. All matching non-NULL values become `[REDACTED]` **before** storage.
- Up to 16 active results of at most 4 MiB each after positional JSON
  encoding. An oversized result or full store fails without cutting rows
  or displacing active IDs. A save publishes one new ID atomically.
- IDs last 15 minutes by default. Set `--ttl` from `1s` to `1h`.
  Reading never renews an ID. Expiry blocks reads immediately, with no
  background service. Successful saves remove expired entries. Run
  `lazydb analysis prune --json` to clear expired entries separately.
  Delete one ID with `analysis delete ID`, even if it is expired or
  unreadable. Both commands return a `deleted` count.
- The private `analyses` directory beside `config.json` contains a
  SQLite store of encrypted results and a separate local key. The directory
  and its lazydb parent must be owner-only on Unix (0700). Files use
  0600. Windows inherits the user's directory ACL. Protect the entire
  directory and its backups. Someone with both files can recover data.
  Deleting an entry cannot recall previously displayed rows or copies.

Use `lazydb help analysis save --json` for flags and the response schema.
Exit 2 indicates invalid input, flags or ID syntax. Exit 1 includes
missing, expired and unreadable results. Check errors on stderr. A failed
read never falls back to another result or issues a query.
