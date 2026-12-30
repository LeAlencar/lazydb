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

Use `analysis read --json` to emit all supplied rows
in the positional [render](render.md) format. The table preview shows at
most 200 rows and flags any truncation. JSON preserves the original
truncation flag. The [statistics](stats.md) above describe only those
two rows. Repeat `--mask email` on `stats` to omit those columns if
summarizing the entire result. A new save from a read needs its own
mask declarations. The replacements cannot be reversed.

## Open a saved analysis in a terminal

After an authorized save, an agent can return the single command
`lazydb open ID` to the local operator. Replace `ID` with the exact
32-character lowercase hexadecimal `id` from the successful save.
For example, a handoff might look like this.

```sh
lazydb open 0123456789abcdef0123456789abcdef
```

The example ID is illustrative. Share the command privately and flag any
partial result. The operator needs the same local store. No SQL, credentials,
source paths or database grants are needed. Use `lazydb open ID --json`
to check the metadata without showing cells or labels. It returns the same
object as `analysis inspect`. Redirected output requires an explicit JSON
selector. Missing, expired or damaged items fail without querying a database
or selecting another result.

The viewer opens the saved rows once. **PARTIAL** means the producer
reported truncation. The header shows the row position and total, and
masked column indexes starting at zero. Long mask lists collapse to a
count. Capture and expiry times are UTC. In a very small window, enlarge
it to see the times or use the JSON check for precise timestamps and the
full mask list. Expiry stops new reads. An already open view retains its
in-memory snapshot until closed.

Use the [render viewer controls](render.md#browse-the-rows-in-a-terminal)
to move, search, pin, inspect a record or copy a cell. These actions can
only access the already masked result.

### Try the handoff in isolation

Run this in a Linux terminal with `jq`. The subshell uses a temporary
configuration and no database target. In the viewer, press **Enter**,
type `/email` and press **Enter**, then **n** to find the second
`email`. Press **→** to see its NULL in row two. Narrow the terminal,
then widen it again. Press **Esc** to return to the grid and **q** to
quit. The final metadata check should report an expired result.

```sh
(
  set -eu
  tmp=$(mktemp -d)
  trap 'rm -rf -- "$tmp"' EXIT
  export XDG_CONFIG_HOME="$tmp"
  unset LAZYDB_DSN LAZYDB_AUDIT_DIR
  rows='{"columns":["email","email","city"],"rows":[["a","b","Belém"],["c",null,"東京"]],"truncated":true}'
  saved=$(printf '%s\n' "$rows" | lazydb analysis save --mask email --json)
  id=$(printf '%s\n' "$saved" | jq -er .id)
  printf 'lazydb open %s\n' "$id"
  lazydb open "$id" --json
  lazydb open "$id"
  short=$(printf '%s\n' "$rows" | lazydb analysis save --mask email --ttl 1s --json)
  sleep 2
  lazydb open "$(printf '%s\n' "$short" | jq -er .id)" --json
)
```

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
