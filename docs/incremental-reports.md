# Resume a saved report

Use `lazydb report incremental` to export one interval of changes to a new CSV.
Choose a saved profile with `--conn` and a reviewed [template](report-templates.md).
Supply an inclusive `--lower` on the first run and an exclusive `--upper` on
every run. After success, the next run starts at the previous upper bound.
A [normal run](reports.md) never reads or advances this checkpoint.

## Try two windows

This Unix example uses a temporary configuration and the built-in demo through
a saved environment profile. The two CSV files contain three and four orders,
respectively. The first invocation only prints an offline plan.

```sh
(
  set -eu
  work=$(mktemp -d)
  export HOME="$work" XDG_CONFIG_HOME="$work/config" WINDOW_DEMO=demo:
  lazydb connections add reader --env WINDOW_DEMO
  reports="$(dirname "$(lazydb config path --format table)")/reports"
  mkdir -p "$reports"
  cat >"$reports/orders.sql" <<'SQL'
SELECT id, customer_id, status
FROM orders
WHERE id >= {{lower:int}} AND id < {{upper:int}}
ORDER BY id
SQL
  lazydb --conn reader report incremental orders --mask customer_id \
    --lower 101 --upper 104 --csv "$work/first.csv" --dry-run --json
  lazydb --conn reader report incremental orders --mask customer_id \
    --lower 101 --upper 104 --csv "$work/first.csv" --json
  lazydb --conn reader report incremental orders --mask customer_id \
    --upper 108 --csv "$work/second.csv" --json
)
```

An increasing insert ID only picks up inserts. To include updates, use a
non-null revision or a last-modified time updated on **every** relevant
change. For example, store UTC microseconds as signed integers and use a
stable unique key to order records with the same timestamp.

```sql
SELECT id, modified_us, total
FROM orders
WHERE tenant_id = {{tenant:int}}
  AND modified_us >= {{lower:int}} AND modified_us < {{upper:int}}
ORDER BY modified_us, id
```

Bind `--param tenant=7` on every run. An index on
`(tenant_id, modified_us, id)` can support this filter and order. Check the
plan on your database. All ties at the upper bound belong to the next
window. The cursor comes from the supplied upper bound, independent of
the last returned row. Even an empty interval with increasing bounds writes
the header, checks all masks and advances. Equal or decreasing bounds fail.

## Template and output rules

- Start with one read-only `SELECT`. Use the two adjacent comparisons
  shown above after `WHERE` or `AND`, with the same unquoted column or
  `alias.column` on both sides. Use each marker exactly once. Both types
  must be `int`, `date` (`YYYY-MM-DD`) or `month` (`YYYY-MM`). The latter
  two bind ISO strings. Match the database's ordering and precision.
  Use `--param` only for other typed values. The driver binds all values.
- After the pair, end the statement or continue with `AND` or `ORDER BY`.
  Avoid disjunctions, set operations and SQL row caps. The conservative
  check rejects the words `OR`, `UNION`, `INTERSECT`, `EXCEPT`, `LIMIT`,
  `OFFSET`, `FETCH`, `TOP` and `ROWNUM` even in strings and comments.
  Review the complete query for hidden limits, joins that exclude changes
  and unstable ordering. lazydb checks the predicate shape and uses the
  [read-only query path](../README.md#read-only-query-limits). It cannot
  prove what a view or query returns.
- Supply one new `--csv FILE`. To use a [preset](report-presets.md), replace
  the template name with `--preset NAME`. The preset must specify only CSV
  and leave both window markers required. Profile and preset masks, `--mask`
  and `--mask-suggested` all apply before writing. Repeat the same selectors.
  An unmatched required mask fails even for zero rows.
- A positive `--limit` acts as a guard. If another row exists, the command
  fails and discards the staged CSV. Retry without the cap or with a smaller
  time interval. A single group of ties must fit in full. Use `--timeout`
  for a longer operation if needed. Success returns the usual
  [receipt](receipts.md) with `truncated: false`.

## Inspect and recover

`--dry-run` checks the template, bindings, local profile, mask settings and
checkpoint. Its `mode` is `initial`, `resume` or `reset`. It reports the
bound type, interval convention, explicit selector count, suggestion setting
and limit. It skips credential resolution, the live target check, connection,
column matching, audit logging and file creation. A plan takes no lock and
can become stale. Use `lazydb help report incremental --json` for schemas.

Each resolved profile name, template name and set of typed filter values
has an independent checkpoint. A client alias and the corresponding profile
share one. Changing filters starts or resumes that other scope. A new scope
requires an explicit start. The same scope refuses changed SQL bytes,
mask settings or resolved target, including the SSH route. Rotating a
credential can change the target fingerprint. Changes behind an unchanged
URL, such as a server restore or a change to a view, can go undetected.

To deliberately replay or replace an existing checkpoint, review the target,
filters, SQL and masks, then supply **all three** of `--reset --yes --lower VALUE`
with the new upper bound and a fresh CSV path. Plan it first with `--dry-run`.
A reset can skip or repeat data. The replacement takes effect only after
a complete export. It leaves earlier CSV files alone.

- Live runs hold an OS lock for the scope until the checkpoint operation
  ends. A competing writer receives `busy`. Wait for it to finish and
  recheck the interval. Locks are released on process exit.
- Use trusted local directories that support hard links and locking. lazydb
  syncs and closes a private staged CSV, publishes it without overwriting
  existing paths, then syncs and atomically replaces the checkpoint. Unix
  also syncs the directories. Windows relies on inherited ACLs and filesystem
  metadata persistence. A failed query, truncated result or interruption
  before publication leaves the previous cursor intact.
- The CSV and checkpoint are separate files. A crash between them can leave
  a complete CSV with the previous checkpoint. A crash after checkpoint
  replacement can lose the receipt. Stop other writers, check the CSV and
  repeat the same bounds with `--dry-run` before retrying. If the plan still
  succeeds, replay with a fresh filename and deduplicate. If the starting
  bound already exists or the upper bound no longer advances, reconcile
  the existing file before any reset. Stray `.lazydb-*` and
  `.checkpoint-*` files from a hard stop are never resumed.
- The private `report-checkpoints` directory beside `config.json` contains
  scope digests as filenames, lock files and checksummed checkpoints with
  the exclusive upper cursor and definition and target fingerprints. Unix
  permissions are `0700` for the directory and `0600` for files. Keep this
  directory private and back it up. Digests can reveal equality or allow
  guessing predictable inputs. Use non-secret filters and bounds. Keep
  secrets out of command arguments and filenames. Restore damaged state
  from a trusted backup. Checkpoints contain no SQL, filter values, rows,
  output paths, mask labels or credentials.

Choose a cutoff behind the source's commit and replication lag. Late arrivals
or backdated updates below a committed boundary can be missed. Several
updates between runs can collapse into one visible row. Hard deletes need
tombstones or a separate change log. Retries read current data again and
can repeat records. For overlapping recovery windows, deduplicate downstream
by key and revision. This workflow provides no exactly-once delivery guarantee.
