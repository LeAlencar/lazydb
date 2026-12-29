# Block unexpected row counts before packaging

Add one or more inclusive bounds to [report deliver](report-deliver.md).
Pass the reviewed thresholds on each invocation. Every supplied rule must
pass. Omit the flags to keep the usual behavior.

| Flag | Allowed result |
| --- | --- |
| `--min-rows N` | At least N rows |
| `--max-rows N` | At most N rows, including zero for an empty result |
| `--max-drop-percent P` | At most P percent fewer rows than the baseline (0–100) |
| `--max-rise-percent P` | At most P percent more rows than the baseline |

Use nonnegative decimal integers. A zero percentage forbids any change
in that direction. Equality passes. Lazydb compares the absolute change
times 100 with the baseline times P using exact integers. A drop from
three rows to two fails 33 and passes 34.

These checks use the same complete, masked export that supplies the
documents. They add no database reads. Required profile masks,
`--require-mask`, completeness and any [result contract](result-contracts.md)
still apply. Use a contract for column rules or additional count bounds.
`--dry-run` checks the thresholds offline and defers the result and baseline.

## Choose a reference

Absolute bounds need no history. For either percentage, specify
`--conn PROFILE` (or a client alias) and `--delivery-id ID` for the
**current** delivery. Use a public report-style name and reuse it on retries.
First retain a reviewed [saved report](report-templates.md) export with
`report run --conn PROFILE --keep-receipts N --delivery-id OTHER_ID`.
The quality check itself only reads history.

Lazydb uses the newest compatible, complete prior delivery in local receipt
order, skipping the current ID. Only the newest retained attempt per other
ID counts, even when that attempt changed filters or was incomplete.
[Trend scope](receipt-trends.md) must match, including client ownership,
resolved profile and target, template name and bytes, typed arguments,
masks and row cap. Untagged records cannot match. With `--period`, the
current bindings and effective cap define the scope. The independent
previous-period SQL read supplies the period comparison only.

A failed rule exits 1, removes this run's staging files and reserved ZIP,
and produces no success receipt. With `--json`, read `error.quality_rule` on
stderr. It contains only a fixed identifier.

- `min_rows`, `max_rows`, `max_drop_percent`, `max_rise_percent` identify
  the breached bound.
- `missing_baseline` means no usable reference, including empty history,
  unknown or incompatible scope, lost trend key or only retries.
- `empty_baseline` blocks a percentage check against zero rows, even when
  the current result is empty. Use absolute bounds for this case.
- `history_unavailable` means reading the local history failed.

## Reproduce an unexpected drop

With Python 3, SQLite and lazydb on PATH, run this in a Unix shell. It
creates an isolated configuration and shrinks a synthetic table from ten
rows to two. The 80% drop exceeds the reviewed 25% maximum.

```sh
(
  set -eu
  umask 077
  work=$(mktemp -d)
  export HOME="$work" XDG_CONFIG_HOME="$work/config"
  unset LAZYDB_DSN LAZYDB_AUDIT_DIR
  reports="$(dirname "$(lazydb config path --format table)")/reports"
  mkdir -p "$reports"
  echo 'SELECT id FROM orders ORDER BY id' > "$reports/orders.sql"
  python3 - "$work/sample.db" <<'PY'
import sqlite3, sys
with sqlite3.connect(sys.argv[1]) as db:
    db.execute("CREATE TABLE orders(id INTEGER PRIMARY KEY)")
    db.executemany("INSERT INTO orders VALUES (?)", [(i,) for i in range(10)])
PY
  lazydb connections add reader --sqlite "$work/sample.db" --json
  lazydb --conn reader report run orders --delivery-id day1 \
    --keep-receipts 10 --csv "$work/seed.csv" --require-complete --json
  python3 - "$work/sample.db" <<'PY'
import sqlite3, sys
with sqlite3.connect(sys.argv[1]) as db:
    db.execute("DELETE FROM orders WHERE id >= 2")
PY
  status=0
  lazydb --conn reader report deliver orders --delivery-id day2 \
    --min-rows 1 --max-drop-percent 25 --output-format csv \
    --zip "$work/day2.zip" --json || status=$?
  test "$status" = 1
  test ! -e "$work/day2.zip"
  lazydb receipts list reader --json
)
```

Expect `max_drop_percent` on stderr and only the ten-row seed in history.
Investigate the source before retrying. A matching count alone cannot
verify the contents or establish that the retained baseline is trustworthy.
